package ssf

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var manila = time.FixedZone("PHT", 8*3600)

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02T15:04", s, manila)
	if err != nil {
		panic(err)
	}
	return t
}

func must(t *testing.T) func(Entry, error) {
	return func(_ Entry, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func refuse(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected a refusal containing %q, got none", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("refusal %q does not contain %q", err.Error(), want)
	}
}

// facility: one kiln, 8 h a day Mon–Fri at ₱150/h from 1 Dec 2026; two members.
func facility(t *testing.T) *Ledger {
	t.Helper()
	l := New()
	now := at("2026-12-01T08:00")
	must(t)(l.AddEquipment(EquipmentInput{Name: "Gas kiln", Hours: "8", Weekdays: []int{1, 2, 3, 4, 5}, Rate: "150", From: "2026-12-01"}, now))
	must(t)(l.AddMember(MemberInput{Name: "Sta. Ana Pottery", Place: "Sta. Ana", Phone: "0917 123 4567"}, now))
	must(t)(l.AddMember(MemberInput{Name: "Liwayway Crafts", Place: "Poblacion"}, now))
	return l
}

func line(member, out, unit, fee string) LineInput {
	return LineInput{Member: member, Output: out, Unit: unit, Fee: fee, Basis: "rate"}
}

// ---------- hazard 1: utilization ----------

func TestUtilizationHandCalculation(t *testing.T) {
	l := facility(t)
	// Week of Mon 7 Dec – Sun 13 Dec 2026: 5 open days × 8 h = 40 h available.
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T14:00", Lines: []LineInput{line("M-001", "40", "pcs", "900")}}, at("2026-12-07T15:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-09T08:00", End: "2026-12-09T12:30", Lines: []LineInput{line("M-002", "12", "pcs", "675")}}, at("2026-12-09T13:00")))
	r, err := l.Report("2026-12-07", "2026-12-13", at("2026-12-20T09:00"))
	if err != nil {
		t.Fatal(err)
	}
	m := r.Machines[0]
	if m.Available != 40*60 || m.Used != 6*60+4*60+30 {
		t.Fatalf("available %d used %d, want 2400 and 630", m.Available, m.Used)
	}
	// 630 / 2400 = 26.25 % -> 26.3 % rounded half up
	if m.Utilization != "26.3%" {
		t.Fatalf("utilization %s, want 26.3%%", m.Utilization)
	}
	if r.Unique != 2 || r.Charged != 157500 {
		t.Fatalf("unique %d charged %d", r.Unique, r.Charged)
	}
}

func TestCapacityChangeDoesNotRewriteEarlierDays(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T12:00", Lines: []LineInput{line("M-001", "1", "firing", "600")}}, at("2026-12-07T13:00")))
	before, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-20T09:00"))
	// From 14 Dec the kiln runs 10 h a day, Mon–Sat.
	must(t)(l.AddEquipment(EquipmentInput{ID: "E-001", Name: "Gas kiln", Hours: "10", Weekdays: []int{6, 1, 2, 3, 4, 5}, Rate: "150", From: "2026-12-14", Reason: "second shift"}, at("2026-12-13T09:00")))
	after, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-20T09:00"))
	if before.Machines[0].Available != after.Machines[0].Available || after.Machines[0].Available != 480 {
		t.Fatalf("a later capacity changed an earlier day: %d then %d", before.Machines[0].Available, after.Machines[0].Available)
	}
	week, _ := l.Report("2026-12-14", "2026-12-19", at("2026-12-20T09:00"))
	if week.Machines[0].Available != 6*600 {
		t.Fatalf("new capacity: %d minutes, want 3600", week.Machines[0].Available)
	}
}

func TestBackdatedCapacityNeedsConfirmation(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T12:00", Lines: []LineInput{line("M-001", "1", "firing", "600")}}, at("2026-12-07T13:00")))
	_, err := l.AddEquipment(EquipmentInput{ID: "E-001", Name: "Gas kiln", Hours: "4", Weekdays: []int{1, 2, 3, 4, 5}, From: "2026-12-01", Reason: "it was really 4 h"}, at("2026-12-10T09:00"))
	refuse(t, err, "will change the utilization of those days")
	must(t)(l.AddEquipment(EquipmentInput{ID: "E-001", Name: "Gas kiln", Hours: "4", Weekdays: []int{1, 2, 3, 4, 5}, From: "2026-12-01", Reason: "it was really 4 h", ConfirmBackdate: true}, at("2026-12-10T09:00")))
	r, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-10T09:00"))
	if r.Machines[0].Available != 240 || len(r.Machines[0].Bases) != 1 || !strings.Contains(r.Machines[0].Bases[0], "v2") {
		t.Fatalf("the confirmed correction should govern and be named: %+v", r.Machines[0])
	}
}

func TestFutureDaysAreNotIdleCapacity(t *testing.T) {
	l := facility(t)
	r, err := l.Report("2026-12-01", "2026-12-31", at("2026-12-09T10:00"))
	if err != nil {
		t.Fatal(err)
	}
	// 1–9 Dec 2026: Tue 1 .. Fri 4 (4 days), Mon 7 .. Wed 9 (3 days) = 7 days × 8 h
	if !r.Partial || r.Through != "2026-12-09" || r.Machines[0].Available != 7*480 {
		t.Fatalf("partial %v through %s available %d", r.Partial, r.Through, r.Machines[0].Available)
	}
	if _, err := l.Report("2027-01-01", "2027-01-31", at("2026-12-09T10:00")); err == nil {
		t.Fatal("a period that has not started should be refused")
	}
}

func TestOvernightSessionSplitsAcrossDaysAndPeriod(t *testing.T) {
	l := facility(t)
	// A firing from Fri 11 Dec 20:00 to Sat 12 Dec 06:00: 4 h on Friday, 6 h on a closed Saturday.
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ben", Start: "2026-12-11T20:00", End: "2026-12-12T06:00", Lines: []LineInput{line("M-001", "1", "firing", "1500")}}, at("2026-12-12T07:00")))
	fri, _ := l.Report("2026-12-11", "2026-12-11", at("2026-12-20T09:00"))
	sat, _ := l.Report("2026-12-12", "2026-12-12", at("2026-12-20T09:00"))
	if fri.Machines[0].Used != 240 || sat.Machines[0].Used != 360 {
		t.Fatalf("split %d / %d, want 240 / 360", fri.Machines[0].Used, sat.Machines[0].Used)
	}
	if sat.Machines[0].Available != 0 || sat.Machines[0].Utilization != "n/a" || sat.Machines[0].ClosedUse != 360 {
		t.Fatalf("closed Saturday: %+v", sat.Machines[0])
	}
	// The fee and the beneficiary go with the day the session started.
	if fri.Charged != 150000 || sat.Charged != 0 || fri.Unique != 1 || sat.Unique != 0 {
		t.Fatalf("fees/beneficiaries by start day: fri %d/%d sat %d/%d", fri.Charged, fri.Unique, sat.Charged, sat.Unique)
	}
	found := false
	for _, w := range sat.Warnings {
		found = found || strings.Contains(w, "set as closed")
	}
	if !found {
		t.Fatal("use on a closed day must be named")
	}
}

func TestOverCapacityIsFlaggedNotHidden(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T06:00", End: "2026-12-07T18:00", Lines: []LineInput{line("M-001", "1", "firing", "0")}}, at("2026-12-07T19:00")))
	r, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-08T09:00"))
	if !r.Machines[0].Over || r.Machines[0].Utilization != "150.0%" {
		t.Fatalf("12 h on an 8 h day: %+v", r.Machines[0])
	}
	if !strings.Contains(strings.Join(r.Warnings, " "), "set lower than the machine was really run") {
		t.Fatal("over 100% must be explained")
	}
}

func TestNoMachinesAndNoSessionsAreNotZeroAllClear(t *testing.T) {
	l := New()
	r, err := l.Report("2026-12-01", "2026-12-07", at("2026-12-08T09:00"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Utilization != "n/a" {
		t.Fatalf("utilization with no machines is %q, want n/a", r.Utilization)
	}
	text := strings.Join(r.Warnings, " ")
	if !strings.Contains(text, "No machines") || !strings.Contains(text, "incomplete, not zero") {
		t.Fatalf("warnings: %v", r.Warnings)
	}
}

// ---------- hazard 2: beneficiaries counted twice ----------

func TestLookAlikeMemberIsRefusedUntilConfirmed(t *testing.T) {
	l := facility(t)
	_, err := l.AddMember(MemberInput{Name: "STA ANA  pottery"}, at("2026-12-02T09:00"))
	if err == nil || !strings.Contains(err.Error(), "M-001") {
		t.Fatalf("expected a look-alike refusal naming M-001, got %v", err)
	}
	_, err = l.AddMember(MemberInput{Name: "Bagong Pottery", Phone: "+63 917-123-4567"}, at("2026-12-02T09:00"))
	refuse(t, err, "same phone number")
	must(t)(l.AddMember(MemberInput{Name: "Sta Ana Pottery", SameNameOK: true}, at("2026-12-02T09:00")))
	if got := l.LookAlikes(); len(got) != 1 || got[0].A != "M-001" || got[0].B != "M-003" {
		t.Fatalf("look-alikes %+v", got)
	}
}

func TestSharedFiringCountsEachMemberOnceAndHoursOnce(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T16:00",
		Lines: []LineInput{line("M-001", "30", "pcs", "600"), line("M-002", "20", "pcs", "600")}}, at("2026-12-07T17:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T10:00",
		Lines: []LineInput{line("M-001", "5", "pcs", "300")}}, at("2026-12-08T11:00")))
	r, _ := l.Report("2026-12-07", "2026-12-08", at("2026-12-09T09:00"))
	if r.Unique != 2 || r.Machines[0].Used != 600 || r.Sessions != 2 {
		t.Fatalf("unique %d used %d sessions %d", r.Unique, r.Machines[0].Used, r.Sessions)
	}
	if r.Machines[0].Outputs[0].Text != "55 pcs" {
		t.Fatalf("output %+v", r.Machines[0].Outputs)
	}
	_, err := l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T10:00",
		Lines: []LineInput{line("M-002", "1", "pcs", "0")}}, at("2026-12-08T11:00"))
	refuse(t, err, "already logged as running")
	_, err = l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-09T08:00", End: "2026-12-09T10:00",
		Lines: []LineInput{line("M-002", "1", "pcs", "0"), line("M-002", "1", "pcs", "0")}}, at("2026-12-09T11:00"))
	refuse(t, err, "on this session twice")
}

func TestNewAndCumulativeBeneficiaries(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-02T08:00", End: "2026-12-02T09:00", Lines: []LineInput{line("M-001", "1", "pcs", "150")}}, at("2026-12-02T10:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T09:00", Lines: []LineInput{line("M-001", "1", "pcs", "150"), line("M-002", "1", "pcs", "150")}}, at("2026-12-08T10:00")))
	r, _ := l.Report("2026-12-07", "2026-12-13", at("2026-12-20T09:00"))
	if r.Unique != 2 || r.NewCount != 1 || r.Cumulative != 2 || r.Enrolled != 2 {
		t.Fatalf("unique %d new %d cumulative %d enrolled %d", r.Unique, r.NewCount, r.Cumulative, r.Enrolled)
	}
}

func TestOutputUnitsAreNeverAdded(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T09:00", Lines: []LineInput{line("M-001", "1.5", "kg", "150"), line("M-002", "10", " PCS ", "0")}}, at("2026-12-07T10:00")))
	r, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-08T09:00"))
	if len(r.Machines[0].Outputs) != 2 || r.Machines[0].Outputs[0].Text != "1.5 kg" || r.Machines[0].Outputs[1].Text != "10 pcs" {
		t.Fatalf("outputs %+v", r.Machines[0].Outputs)
	}
	if !strings.Contains(strings.Join(r.Warnings, " "), "different units") {
		t.Fatal("mixed units must be named")
	}
}

// ---------- hazard 3: fees ----------

func TestFeeAtRateRounding(t *testing.T) {
	cases := []struct {
		rate    int64
		minutes int
		fee     int64
		rounded bool
	}{
		{15000, 60, 15000, false},
		{15000, 90, 22500, false},
		{10000, 20, 3333, true}, // 3333.33
		{10000, 40, 6667, true}, // 6666.67
		{100, 18, 30, false},    // ₱1/h for 18 min = 30 centavos exactly
		{1, 30, 1, true},        // 0.5 centavo rounds up
		{1, 29, 0, true},        // rounded to nothing, and says so
	}
	for _, c := range cases {
		fee, rounded := FeeAtRate(c.rate, c.minutes)
		if fee != c.fee || rounded != c.rounded {
			t.Errorf("FeeAtRate(%d, %d) = %d %v, want %d %v", c.rate, c.minutes, fee, rounded, c.fee, c.rounded)
		}
	}
}

func TestSuggestFeeSaysWhenRoundedToNothing(t *testing.T) {
	l := New()
	must(t)(l.AddEquipment(EquipmentInput{Name: "Loom", Hours: "8", Weekdays: []int{1}, Rate: "0.01", From: "2026-12-01"}, at("2026-12-01T08:00")))
	s, err := l.SuggestFee("E-001", "2026-12-07T08:00", "2026-12-07T08:29")
	if err != nil {
		t.Fatal(err)
	}
	if s.Fee != 0 || !strings.Contains(s.Note, "too short") {
		t.Fatalf("%+v", s)
	}
}

func TestParsePesosCommas(t *testing.T) {
	good := map[string]int64{"1,250.50": 125050, "1,00,000": 10000000, "100,000": 10000000, "₱80": 8000, "80.5": 8050, ".5": 50, "0": 0, "PHP 1,250": 125000}
	for in, want := range good {
		got, err := ParsePesos(in)
		if err != nil || got != want {
			t.Errorf("ParsePesos(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"1,5", "80,50", "1,00,00", "12,34,5", "1.2.3", "1.234", "-5", "", "abc", "1,0000"} {
		if _, err := ParsePesos(in); err == nil {
			t.Errorf("ParsePesos(%q) should be refused", in)
		}
	}
	if _, err := ParsePesos("80,50"); err == nil || !strings.Contains(err.Error(), "80,50") {
		t.Errorf("the refusal must quote what was typed: %v", err)
	}
	if q, err := ParseQty("1,200.125"); err != nil || q != 1200125 {
		t.Errorf("ParseQty = %d %v", q, err)
	}
	if h, err := ParseHours("7.5"); err != nil || h != 450 {
		t.Errorf("ParseHours(7.5) = %d %v", h, err)
	}
	if _, err := ParseHours("7.33"); err == nil {
		t.Error("7.33 hours is not whole minutes and should be refused")
	}
}

func TestPaymentsCollectionAndOutstanding(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-04T08:00", End: "2026-12-04T12:00", Lines: []LineInput{line("M-001", "10", "pcs", "600")}}, at("2026-12-04T13:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T10:00", Lines: []LineInput{line("M-002", "4", "pcs", "300")}}, at("2026-12-08T11:00")))
	// paid the 4 Dec session on 8 Dec: collected in the week of the 7th, charged in the week before
	must(t)(l.Pay(PaymentInput{Session: "S-001", Member: "M-001", Amount: "600", Date: "2026-12-08", Receipt: "OR 0001"}, at("2026-12-08T12:00")))
	must(t)(l.Pay(PaymentInput{Session: "S-002", Member: "M-002", Amount: "100", Date: "2026-12-08", Receipt: "OR 0002"}, at("2026-12-08T12:00")))
	_, err := l.Pay(PaymentInput{Session: "S-002", Member: "M-002", Amount: "200.01", Date: "2026-12-08", Receipt: "OR 0003"}, at("2026-12-08T12:00"))
	refuse(t, err, "more than the ₱200.00 still owed")
	_, err = l.Pay(PaymentInput{Session: "S-002", Member: "M-002", Amount: "50", Date: "2026-12-08", Receipt: "or-0002"}, at("2026-12-08T12:00"))
	refuse(t, err, "already recorded")
	_, err = l.Pay(PaymentInput{Session: "S-002", Member: "M-001", Amount: "50", Date: "2026-12-08", Receipt: "OR 9"}, at("2026-12-08T12:00"))
	refuse(t, err, "not on session")
	_, err = l.Pay(PaymentInput{Session: "S-002", Member: "M-002", Amount: "50", Date: "2026-12-09", Receipt: "OR 9"}, at("2026-12-08T12:00"))
	refuse(t, err, "after today")

	r, _ := l.Report("2026-12-07", "2026-12-13", at("2026-12-20T09:00"))
	if r.Charged != 30000 || r.Collected != 70000 || r.Outstanding != 20000 {
		t.Fatalf("charged %d collected %d outstanding %d", r.Charged, r.Collected, r.Outstanding)
	}
	prev, _ := l.Report("2026-12-01", "2026-12-06", at("2026-12-20T09:00"))
	if prev.Charged != 60000 || prev.Collected != 0 || prev.Outstanding != 60000 {
		t.Fatalf("week before: charged %d collected %d outstanding %d", prev.Charged, prev.Collected, prev.Outstanding)
	}
	if o := l.Outstanding(); len(o) != 1 || o[0].Due != 20000 {
		t.Fatalf("outstanding %+v", o)
	}
}

func TestSessionBeforeServiceAndInFutureRefused(t *testing.T) {
	l := facility(t)
	_, err := l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-11-30T08:00", End: "2026-11-30T09:00", Lines: []LineInput{line("M-001", "1", "pcs", "150")}}, at("2026-12-01T10:00"))
	refuse(t, err, "in service from 2026-12-01")
	_, err = l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T12:00", Lines: []LineInput{line("M-001", "1", "pcs", "150")}}, at("2026-12-07T09:00"))
	refuse(t, err, "after the time it is being recorded")
	_, err = l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T09:00", Lines: []LineInput{{Member: "M-001", Output: "1", Unit: "pcs", Fee: "", Basis: "rate"}}}, at("2026-12-07T10:00"))
	refuse(t, err, "type 0 for free use")
}

// ---------- hazard 4: double booking ----------

func TestBookingClashRefusedAndCancelledSlotFreed(t *testing.T) {
	l := facility(t)
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-001", Start: "2026-12-14T08:00", End: "2026-12-14T12:00"}, at("2026-12-07T09:00")))
	_, err := l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-14T11:30", End: "2026-12-14T13:00"}, at("2026-12-07T09:00"))
	refuse(t, err, "B-001 already holds")
	// touching is not overlapping
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-14T12:00", End: "2026-12-14T13:00"}, at("2026-12-07T09:00")))
	_, err = l.CancelBooking(VoidInput{Target: "B-001"}, at("2026-12-07T09:05"))
	refuse(t, err, "say why")
	must(t)(l.CancelBooking(VoidInput{Target: "B-001", Reason: "member asked"}, at("2026-12-07T09:05")))
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-14T11:00", End: "2026-12-14T12:00"}, at("2026-12-07T09:10")))
	_, err = l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-14T11:00", End: "2026-12-14T11:00"}, at("2026-12-07T09:10"))
	refuse(t, err, "not after it starts")
}

func TestBookingOutcomes(t *testing.T) {
	l := facility(t)
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-001", Start: "2026-12-07T08:00", End: "2026-12-07T12:00"}, at("2026-12-01T09:00")))
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-08T08:00", End: "2026-12-08T12:00"}, at("2026-12-01T09:00")))
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-11T08:00", End: "2026-12-11T12:00"}, at("2026-12-01T09:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Booking: "B-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T11:00", Lines: []LineInput{line("M-001", "1", "pcs", "450")}}, at("2026-12-07T12:00")))
	_, err := l.CancelBooking(VoidInput{Target: "B-001", Reason: "x"}, at("2026-12-07T13:00"))
	refuse(t, err, "was used by session S-001")
	r, _ := l.Report("2026-12-07", "2026-12-13", at("2026-12-09T09:00"))
	if r.Bookings.Made != 3 || r.Bookings.Used != 1 || r.Bookings.NoShow != 1 || r.Bookings.Ahead != 1 {
		t.Fatalf("bookings %+v", r.Bookings)
	}
}

// ---------- hazard 5: corrections, replay order, tampering ----------

func TestCorrectionLateGivesSameTotalsAsInOrder(t *testing.T) {
	// In order: the session is logged right the first time.
	a := facility(t)
	must(t)(a.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-002", "5", "pcs", "300")}}, at("2026-12-07T11:00")))
	must(t)(a.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T09:00", Lines: []LineInput{line("M-001", "2", "pcs", "150")}}, at("2026-12-08T11:00")))
	// Late: logged against the wrong member and hours, corrected a week later.
	b := facility(t)
	must(t)(b.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T13:00", Lines: []LineInput{line("M-001", "5", "pcs", "750")}}, at("2026-12-07T14:00")))
	must(t)(b.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T09:00", Lines: []LineInput{line("M-001", "2", "pcs", "150")}}, at("2026-12-08T11:00")))
	_, err := b.LogSession(SessionInput{ID: "S-001", Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-002", "5", "pcs", "300")}}, at("2026-12-15T09:00"))
	refuse(t, err, "say why")
	must(t)(b.LogSession(SessionInput{ID: "S-001", Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-002", "5", "pcs", "300")}, Reason: "wrong member and end time"}, at("2026-12-15T09:00")))

	now := at("2026-12-20T09:00")
	ra, _ := a.Report("2026-12-07", "2026-12-13", now)
	rb, _ := b.Report("2026-12-07", "2026-12-13", now)
	if ra.Machines[0].Used != rb.Machines[0].Used || ra.Charged != rb.Charged || ra.Unique != rb.Unique || ra.Outstanding != rb.Outstanding {
		t.Fatalf("in order %+v / late %+v", ra.Machines[0], rb.Machines[0])
	}
	if rb.Corrected != 1 {
		t.Fatalf("corrected count %d", rb.Corrected)
	}
	s, _ := b.Session("S-001")
	if len(s.History) != 2 || s.History[0].Lines[0].Member != "M-001" {
		t.Fatalf("the original must stay visible: %+v", s.History)
	}
}

func TestCorrectionThatStrandsAPaymentIsRefused(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-001", "5", "pcs", "300")}}, at("2026-12-07T11:00")))
	must(t)(l.Pay(PaymentInput{Session: "S-001", Member: "M-001", Amount: "300", Receipt: "1"}, at("2026-12-07T11:05")))
	_, err := l.LogSession(SessionInput{ID: "S-001", Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-002", "5", "pcs", "300")}, Reason: "wrong member"}, at("2026-12-08T09:00"))
	refuse(t, err, "P-001")
	_, err = l.LogSession(SessionInput{ID: "S-001", Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T09:00", Lines: []LineInput{line("M-001", "5", "pcs", "150")}, Reason: "one hour"}, at("2026-12-08T09:00"))
	refuse(t, err, "more than the corrected fee")
	_, err = l.VoidSession(VoidInput{Target: "S-001", Reason: "duplicate"}, at("2026-12-08T09:00"))
	refuse(t, err, "void them first")
	must(t)(l.VoidPayment(VoidInput{Target: "P-001", Reason: "refunded"}, at("2026-12-08T09:00")))
	must(t)(l.VoidSession(VoidInput{Target: "S-001", Reason: "duplicate"}, at("2026-12-08T09:01")))
	r, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-08T10:00"))
	if r.Sessions != 0 || r.Unique != 0 || r.Machines[0].Used != 0 || r.Voided != 1 || r.Collected != 0 {
		t.Fatalf("a voided session must drop out: %+v", r)
	}
}

func TestHashChainNamesTheTamperedEntry(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-001", "5", "pcs", "300")}}, at("2026-12-07T11:00")))
	must(t)(l.Pay(PaymentInput{Session: "S-001", Member: "M-001", Amount: "300", Receipt: "1"}, at("2026-12-07T11:05")))
	if b := Verify(l.Entries); b != nil {
		t.Fatalf("a fresh chain broke: %+v", b)
	}
	raw, _ := json.Marshal(l.Entries)
	// lower the fee on the session (entry 4) in the serialised file
	tampered := bytes.Replace(raw, []byte(`"fee":30000`), []byte(`"fee":3000`), 1)
	if bytes.Equal(raw, tampered) {
		t.Fatal("the test did not find the fee to change")
	}
	var entries []Entry
	if err := json.Unmarshal(tampered, &entries); err != nil {
		t.Fatal(err)
	}
	b := Verify(entries)
	if b == nil || b.Seq != 4 || !strings.Contains(b.Reason, "changed after it was written") {
		t.Fatalf("break %+v", b)
	}
	// a replayed tampered ledger refuses to take more entries
	re, err := Replay(entries)
	if err == nil {
		_, err = re.AddMember(MemberInput{Name: "New"}, at("2026-12-08T09:00"))
		refuse(t, err, "integrity check at entry 4")
	}
	// the round trip of an untouched file verifies
	var clean []Entry
	_ = json.Unmarshal(raw, &clean)
	if b := Verify(clean); b != nil {
		t.Fatalf("an untouched round trip broke: %+v", b)
	}
	if _, err := Replay(clean); err != nil {
		t.Fatal(err)
	}
}

func TestReplayRefusesAnEntryThatBreaksARule(t *testing.T) {
	l := facility(t)
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-001", Start: "2026-12-14T08:00", End: "2026-12-14T12:00"}, at("2026-12-07T09:00")))
	must(t)(l.Book(BookingInput{Equipment: "E-001", Member: "M-002", Start: "2026-12-14T12:00", End: "2026-12-14T13:00"}, at("2026-12-07T09:00")))
	entries := append([]Entry{}, l.Entries...)
	b := *entries[4].Booking
	b.Start = "2026-12-14T10:00" // overlaps B-001 now
	entries[4].Booking = &b
	if _, err := Replay(entries); err == nil || !strings.Contains(err.Error(), "clashes") {
		t.Fatalf("replay should refuse the clash: %v", err)
	}
}

func TestReportCSVCarriesTheNoticeAndEscapesFormulas(t *testing.T) {
	l := facility(t)
	must(t)(l.AddMember(MemberInput{Name: "=HYPERLINK(\"x\")"}, at("2026-12-07T08:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T08:20", Lines: []LineInput{line("M-003", "1", "pcs", "50")}}, at("2026-12-07T11:00")))
	r, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-08T09:00"))
	var buf bytes.Buffer
	if err := r.WriteCSV(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "not a DTI form") || !strings.Contains(out, "'=HYPERLINK") || strings.Contains(out, ",=HYPERLINK") {
		t.Fatalf("csv:\n%s", out)
	}
	if !strings.Contains(out, "Fees charged on sessions in period (PHP),50.00") {
		t.Fatalf("amounts must be plain numbers without grouping or symbol:\n%s", out)
	}
	if !strings.Contains(out, ",0.33,") { // 20 minutes = 0.33 h
		t.Fatalf("20 minutes should print as 0.33 hours:\n%s", out)
	}
}

// ---------- found in review ----------

func TestCSVEscapesEveryLeadingMinus(t *testing.T) {
	l := facility(t)
	must(t)(l.AddMember(MemberInput{Name: "-2+3+cmd|' /C calc'!A0"}, at("2026-12-07T08:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T09:00", Lines: []LineInput{line("M-003", "1", "pcs", "50")}}, at("2026-12-07T11:00")))
	r, _ := l.Report("2026-12-07", "2026-12-07", at("2026-12-08T09:00"))
	var buf bytes.Buffer
	if err := r.WriteCSV(&buf); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); strings.Contains(out, ",-2+3") || !strings.Contains(out, "'-2+3") {
		t.Fatalf("a cell starting -2+3 runs as a formula in a spreadsheet:\n%s", out)
	}
}

func TestNewBeneficiariesWarnWhenTheLogStartsInThePeriod(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-02T08:00", End: "2026-12-02T09:00", Lines: []LineInput{line("M-001", "1", "pcs", "150")}}, at("2026-12-02T10:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-08T08:00", End: "2026-12-08T09:00", Lines: []LineInput{line("M-002", "1", "pcs", "150")}}, at("2026-12-08T10:00")))
	// The first month of the log: both members read as new, though they may have used the kiln on paper before.
	r, _ := l.Report("2026-12-01", "2026-12-31", at("2026-12-20T09:00"))
	if r.NewCount != 2 || !strings.Contains(strings.Join(r.Warnings, " "), "first session in this log is on 2026-12-02") {
		t.Fatalf("new %d, warnings %v", r.NewCount, r.Warnings)
	}
	// A later period: M-002 is new against a log that already ran before it, so no warning.
	r, _ = l.Report("2026-12-07", "2026-12-13", at("2026-12-20T09:00"))
	if r.NewCount != 1 || strings.Contains(strings.Join(r.Warnings, " "), "first session in this log") {
		t.Fatalf("new %d, warnings %v", r.NewCount, r.Warnings)
	}
}

func TestCorrectedSessionFreesItsOldSlotAndHoldsTheNewOne(t *testing.T) {
	l := facility(t)
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-001", "1", "pcs", "0")}}, at("2026-12-07T15:00")))
	must(t)(l.LogSession(SessionInput{ID: "S-001", Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T12:00", End: "2026-12-07T14:00", Reason: "wrong hours", Lines: []LineInput{line("M-001", "1", "pcs", "0")}}, at("2026-12-07T15:00")))
	must(t)(l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T08:00", End: "2026-12-07T10:00", Lines: []LineInput{line("M-002", "1", "pcs", "0")}}, at("2026-12-07T15:00")))
	_, err := l.LogSession(SessionInput{Equipment: "E-001", Operator: "Ana", Start: "2026-12-07T13:00", End: "2026-12-07T14:30", Lines: []LineInput{line("M-002", "1", "pcs", "0")}}, at("2026-12-07T15:00"))
	refuse(t, err, "already logged as running 2026-12-07T12:00")
	if _, err := Replay(l.Entries); err != nil {
		t.Fatal(err)
	}
}
