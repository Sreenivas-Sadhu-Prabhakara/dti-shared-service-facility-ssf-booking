package ssf

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// The commands below take what a person typed, tidy and check it, and append
// one entry. Every amount arrives as text and is parsed here, so the browser
// never does money arithmetic of its own.

// MemberInput enrols a member, or corrects one when ID is set.
type MemberInput struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Contact string `json:"contact"`
	Phone   string `json:"phone"`
	Place   string `json:"place"`
	Joined  string `json:"joined"`
	Reason  string `json:"reason"`
	// SameNameOK says the operator has looked at the look-alikes the tool
	// named and this really is a different business.
	SameNameOK bool `json:"sameNameOK"`
}

// AddMember enrols or corrects a member.
func (l *Ledger) AddMember(in MemberInput, now time.Time) (Entry, error) {
	m := Member{
		ID:      strings.TrimSpace(in.ID),
		Name:    strings.Join(strings.Fields(in.Name), " "),
		Contact: strings.TrimSpace(in.Contact),
		Phone:   strings.TrimSpace(in.Phone),
		Place:   strings.TrimSpace(in.Place),
		Joined:  strings.TrimSpace(in.Joined),
	}
	if m.ID == "" {
		m.ID = l.NextID("M")
	} else if _, ok := l.members[m.ID]; !ok {
		return Entry{}, fmt.Errorf("there is no member %q to correct", m.ID)
	}
	if m.Joined == "" {
		m.Joined = Today(now)
	}
	if like := l.similar(m); len(like) > 0 && !in.SameNameOK {
		return Entry{}, &LookAlikeError{Matches: like}
	}
	return l.commit(Entry{Kind: KindMember, Member: &m, Reason: strings.TrimSpace(in.Reason)}, now)
}

// LookAlikeError stops a member being entered twice under two spellings.
type LookAlikeError struct{ Matches []string }

func (e *LookAlikeError) Error() string {
	return "this may be a member already enrolled: " + strings.Join(e.Matches, "; ") +
		". Counting one business twice overstates the beneficiaries. If it really is a different business, tick \"this is a different business\" and save again"
}

// EquipmentInput puts a machine in service, or records a new capacity or
// rate for it from a date when ID is set.
type EquipmentInput struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hours    string `json:"hours"` // hours available on each working day, e.g. "8" or "7.5"
	Weekdays []int  `json:"weekdays"`
	Rate     string `json:"rate"` // pesos per hour; blank for none
	From     string `json:"from"`
	Note     string `json:"note"`
	Reason   string `json:"reason"`
	// ConfirmBackdate says the operator knows this version reaches back over
	// sessions already logged and will change the utilization of those days.
	ConfirmBackdate bool `json:"confirmBackdate"`
}

// ParseHours reads hours per day into minutes. Fractions must come to whole
// minutes: 7.5 is 450, 7.33 is refused.
func ParseHours(raw string) (int, error) {
	h, err := parseFixed(raw, 2, "number of hours")
	if err != nil {
		return 0, err
	}
	if h*60%100 != 0 {
		return 0, fmt.Errorf("%q hours is not a whole number of minutes; use steps such as 7.5 or 7.25", raw)
	}
	return int(h * 60 / 100), nil
}

// AddEquipment records a machine or a new version of one.
func (l *Ledger) AddEquipment(in EquipmentInput, now time.Time) (Entry, error) {
	q := Equipment{
		ID:   strings.TrimSpace(in.ID),
		Name: strings.Join(strings.Fields(in.Name), " "),
		From: strings.TrimSpace(in.From),
		Note: strings.TrimSpace(in.Note),
	}
	minutes, err := ParseHours(in.Hours)
	if err != nil {
		return Entry{}, fmt.Errorf("hours per day: %w", err)
	}
	q.MinutesPerDay = minutes
	if strings.TrimSpace(in.Rate) != "" {
		if q.RatePerHour, err = ParsePesos(in.Rate); err != nil {
			return Entry{}, fmt.Errorf("rate per hour: %w", err)
		}
	}
	q.Weekdays = append([]int{}, in.Weekdays...)
	sort.Ints(q.Weekdays)
	if q.From == "" {
		q.From = Today(now)
	}
	if q.ID == "" {
		q.ID = l.NextID("E")
		for _, m := range l.Machines() {
			if Key(m.Name) == Key(q.Name) {
				return Entry{}, fmt.Errorf("machine %s is already called %q; give each machine its own name (Kiln 1, Kiln 2), or change %s's capacity instead", m.ID, m.Name, m.ID)
			}
		}
	} else if _, ok := l.equipment[q.ID]; !ok {
		return Entry{}, fmt.Errorf("there is no machine %q", q.ID)
	}
	q.Version = len(l.equipment[q.ID]) + 1
	if q.Version > 1 && !in.ConfirmBackdate {
		n, first := 0, ""
		for _, id := range l.order["S"] {
			s := l.sessions[id]
			if s.Voided == nil && s.Current.Equipment == q.ID && s.Current.Start[:10] >= q.From {
				n++
				if first == "" || s.Current.Start[:10] < first {
					first = s.Current.Start[:10]
				}
			}
		}
		if n > 0 {
			return Entry{}, fmt.Errorf("this version applies from %s, but %d session(s) on %s from %s are already logged; it will change the utilization of those days in every report. Tick \"I know this changes past days\" to go ahead, or set the date to the day the change really took effect", q.From, n, q.ID, first)
		}
	}
	return l.commit(Entry{Kind: KindEquipment, Equipment: &q, Reason: strings.TrimSpace(in.Reason)}, now)
}

// BookingInput reserves a slot.
type BookingInput struct {
	Equipment string `json:"equipment"`
	Member    string `json:"member"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Note      string `json:"note"`
}

// Book reserves a slot. A slot that overlaps a live booking on the same
// machine is refused, naming the booking it clashes with.
func (l *Ledger) Book(in BookingInput, now time.Time) (Entry, error) {
	b := Booking{
		ID:        l.NextID("B"),
		Equipment: strings.TrimSpace(in.Equipment),
		Member:    strings.TrimSpace(in.Member),
		Start:     strings.TrimSpace(in.Start),
		End:       strings.TrimSpace(in.End),
		Note:      strings.TrimSpace(in.Note),
	}
	return l.commit(Entry{Kind: KindBooking, Booking: &b}, now)
}

// VoidInput cancels a booking, or voids a session or a payment.
type VoidInput struct {
	Target string `json:"target"`
	Reason string `json:"reason"`
}

func (in VoidInput) clean() *Void {
	return &Void{Target: strings.TrimSpace(in.Target), Reason: strings.TrimSpace(in.Reason)}
}

// CancelBooking calls off a reservation; the booking stays in the log.
func (l *Ledger) CancelBooking(in VoidInput, now time.Time) (Entry, error) {
	return l.commit(Entry{Kind: KindBookingCancel, Void: in.clean()}, now)
}

// VoidSession takes a session out of every figure; it stays in the log.
func (l *Ledger) VoidSession(in VoidInput, now time.Time) (Entry, error) {
	return l.commit(Entry{Kind: KindSessionVoid, Void: in.clean()}, now)
}

// VoidPayment takes a payment out of every figure; it stays in the log.
func (l *Ledger) VoidPayment(in VoidInput, now time.Time) (Entry, error) {
	return l.commit(Entry{Kind: KindPaymentVoid, Void: in.clean()}, now)
}

// LineInput is one member's share of a session as typed.
type LineInput struct {
	Member string `json:"member"`
	Output string `json:"output"`
	Unit   string `json:"unit"`
	Fee    string `json:"fee"`
	Basis  string `json:"basis"`
}

// SessionInput logs a session, or corrects one when ID is set.
type SessionInput struct {
	ID        string      `json:"id"`
	Equipment string      `json:"equipment"`
	Booking   string      `json:"booking"`
	Operator  string      `json:"operator"`
	Start     string      `json:"start"`
	End       string      `json:"end"`
	Lines     []LineInput `json:"lines"`
	Note      string      `json:"note"`
	Reason    string      `json:"reason"`
}

// LogSession records a session, or a corrected version of one. The original
// of a corrected session stays in the log and every figure uses the newest
// version, whatever order the entries were made in.
func (l *Ledger) LogSession(in SessionInput, now time.Time) (Entry, error) {
	s := Session{
		ID:        strings.TrimSpace(in.ID),
		Equipment: strings.TrimSpace(in.Equipment),
		Booking:   strings.TrimSpace(in.Booking),
		Operator:  strings.Join(strings.Fields(in.Operator), " "),
		Start:     strings.TrimSpace(in.Start),
		End:       strings.TrimSpace(in.End),
		Note:      strings.TrimSpace(in.Note),
		Lines:     []Line{},
	}
	kind := KindSession
	if s.ID == "" {
		s.ID = l.NextID("S")
	} else {
		kind = KindSessionFix
	}
	for i, li := range in.Lines {
		member := strings.TrimSpace(li.Member)
		if member == "" {
			continue // an empty row the form left behind
		}
		out, err := ParseQty(li.Output)
		if err != nil {
			return Entry{}, fmt.Errorf("line %d (%s), output: %w", i+1, member, err)
		}
		fee, err := ParsePesos(li.Fee)
		if err != nil {
			return Entry{}, fmt.Errorf("line %d (%s), fee: %w (type 0 for free use)", i+1, member, err)
		}
		s.Lines = append(s.Lines, Line{
			Member: member, Output: out, Fee: fee,
			Unit:  strings.ToLower(strings.Join(strings.Fields(li.Unit), " ")),
			Basis: strings.TrimSpace(li.Basis),
		})
	}
	return l.commit(Entry{Kind: kind, Session: &s, Reason: strings.TrimSpace(in.Reason)}, now)
}

// FeeSuggestion is what a machine's hourly rate comes to for a span.
type FeeSuggestion struct {
	Minutes     int    `json:"minutes"`
	RatePerHour int64  `json:"ratePerHour"`
	Fee         int64  `json:"fee"`
	Rounded     bool   `json:"rounded"`
	Note        string `json:"note"`
}

// SuggestFee works out the rate-based fee for a span on a machine, using the
// rate in force on the day the span starts.
func (l *Ledger) SuggestFee(equipment, start, end string) (FeeSuggestion, error) {
	s, _, err := span(start, end)
	if err != nil {
		return FeeSuggestion{}, err
	}
	v, ok := l.CapacityOn(equipment, time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, time.UTC))
	if !ok {
		return FeeSuggestion{}, fmt.Errorf("machine %q is not in service on %s", equipment, start[:10])
	}
	out := FeeSuggestion{Minutes: Minutes(start, end), RatePerHour: v.RatePerHour}
	if v.RatePerHour == 0 {
		out.Note = fmt.Sprintf("%s has no hourly rate set (version %d); type the fee the cooperator charges", v.Name, v.Version)
		return out, nil
	}
	out.Fee, out.Rounded = FeeAtRate(v.RatePerHour, out.Minutes)
	out.Note = fmt.Sprintf("%s an hour × %s = %s", Pesos(v.RatePerHour), Hours(out.Minutes), Pesos(out.Fee))
	if out.Rounded {
		out.Note += " (rounded to the nearest centavo, halves up)"
	}
	if out.Fee == 0 {
		out.Note += "; the time is too short for the rate to reach one centavo"
	}
	return out, nil
}

// PaymentInput records a fee payment.
type PaymentInput struct {
	Session string `json:"session"`
	Member  string `json:"member"`
	Amount  string `json:"amount"`
	Date    string `json:"date"`
	Receipt string `json:"receipt"`
}

// Pay records a payment against one member's line on one session.
func (l *Ledger) Pay(in PaymentInput, now time.Time) (Entry, error) {
	amount, err := ParsePesos(in.Amount)
	if err != nil {
		return Entry{}, fmt.Errorf("amount: %w", err)
	}
	p := Payment{
		ID:      l.NextID("P"),
		Session: strings.TrimSpace(in.Session),
		Member:  strings.TrimSpace(in.Member),
		Amount:  amount,
		Date:    strings.TrimSpace(in.Date),
		Receipt: strings.TrimSpace(in.Receipt),
	}
	if p.Date == "" {
		p.Date = Today(now)
	}
	return l.commit(Entry{Kind: KindPayment, Payment: &p}, now)
}

// Owing is one member's unpaid fee on one session.
type Owing struct {
	Session string `json:"session"`
	Member  string `json:"member"`
	Name    string `json:"name"`
	Date    string `json:"date"`
	Machine string `json:"machine"`
	Fee     int64  `json:"fee"`
	Paid    int64  `json:"paid"`
	Due     int64  `json:"due"`
}

// Outstanding lists every member line on a live session that is not fully
// paid, oldest first.
func (l *Ledger) Outstanding() []Owing {
	out := []Owing{}
	for _, id := range l.order["S"] {
		s := l.sessions[id]
		if s.Voided != nil {
			continue
		}
		for _, ln := range s.Current.Lines {
			paid := l.Paid(id, ln.Member)
			if ln.Fee-paid <= 0 {
				continue
			}
			o := Owing{Session: id, Member: ln.Member, Date: s.Current.Start[:10], Machine: s.Current.Equipment, Fee: ln.Fee, Paid: paid, Due: ln.Fee - paid}
			if m, ok := l.members[ln.Member]; ok {
				o.Name = m.Name
			}
			out = append(out, o)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}
