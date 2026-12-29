package ssf

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"time"
)

// LayoutNotice goes on every report, on screen, in print and in the CSV.
// This file is the only place the report's layout is defined.
const LayoutNotice = "This is this tool's own working layout, not a DTI form. No published DTI report template could be found to check it against. Copy the figures into the format your DTI provincial office gives you, and check them against it before you submit."

// MachineRow is one machine's use over the period.
type MachineRow struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Available    int      `json:"available"` // minutes the capacity settings make available
	Used         int      `json:"used"`      // minutes logged in sessions, inside the period
	ClosedUse    int      `json:"closedUse"` // of Used, minutes on days the machine is set as closed
	Utilization  string   `json:"utilization"`
	Over         bool     `json:"over"` // used more than available: the capacity is set too low
	Sessions     int      `json:"sessions"`
	Fees         int64    `json:"fees"`
	Outputs      []Output `json:"outputs"`
	Bases        []string `json:"bases"` // which capacity versions governed the days counted
	BookedMins   int      `json:"bookedMins"`
	NoShows      int      `json:"noShows"`
	NotInService bool     `json:"notInService"`
}

// Output is a total in one unit. Totals in different units are never added.
type Output struct {
	Unit string `json:"unit"`
	Qty  int64  `json:"qty"`
	Text string `json:"text"`
}

// BeneficiaryRow is one member who used the facility in the period.
type BeneficiaryRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Place    string `json:"place"`
	Sessions int    `json:"sessions"`
	Fees     int64  `json:"fees"`
	New      bool   `json:"new"` // first ever use of the facility falls in the period
}

// Report is the periodic roll-up.
type Report struct {
	From        string           `json:"from"`
	To          string           `json:"to"`
	Through     string           `json:"through"` // the last day counted: To, or today if To is still ahead
	Partial     bool             `json:"partial"`
	Machines    []MachineRow     `json:"machines"`
	Available   int              `json:"available"`
	Used        int              `json:"used"`
	Utilization string           `json:"utilization"`
	Sessions    int              `json:"sessions"`
	People      []BeneficiaryRow `json:"people"`
	Unique      int              `json:"unique"`
	NewCount    int              `json:"newCount"`
	Cumulative  int              `json:"cumulative"` // distinct members who have ever used it, up to Through
	Enrolled    int              `json:"enrolled"`
	Charged     int64            `json:"charged"`     // fees on sessions that started in the period
	Collected   int64            `json:"collected"`   // payments dated in the period, whatever session they were for
	Outstanding int64            `json:"outstanding"` // owed at the end of Through on sessions up to then
	FreeLines   int              `json:"freeLines"`
	Corrected   int              `json:"corrected"`
	Voided      int              `json:"voided"`
	Bookings    BookingCounts    `json:"bookings"`
	LookAlikes  []LookAlike      `json:"lookAlikes"`
	Warnings    []string         `json:"warnings"`
	HeadSeq     int              `json:"headSeq"`
	HeadHash    string           `json:"headHash"`
	Notice      string           `json:"notice"`
}

// BookingCounts is what became of the slots booked in the period.
type BookingCounts struct {
	Made      int `json:"made"`
	Used      int `json:"used"`
	Cancelled int `json:"cancelled"`
	NoShow    int `json:"noShow"`
	Ahead     int `json:"ahead"`
}

func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Report rolls the ledger up for the days from..to inclusive. Days after
// today are not counted, because capacity that has not happened yet is not
// idle; the report says when it stops short.
func (l *Ledger) Report(from, to string, now time.Time) (Report, error) {
	f, err := ParseDay(from)
	if err != nil {
		return Report{}, fmt.Errorf("from: %w", err)
	}
	t, err := ParseDay(to)
	if err != nil {
		return Report{}, fmt.Errorf("to: %w", err)
	}
	if t.Before(f) {
		return Report{}, fmt.Errorf("the period ends on %s, before it starts on %s", to, from)
	}
	today, _ := ParseDay(Today(now))
	if f.After(today) {
		return Report{}, fmt.Errorf("the period starts on %s, which has not come yet", from)
	}
	through := t
	if through.After(today) {
		through = today
	}
	r := Report{From: from, To: to, Through: through.Format(dayLayout), Partial: through.Before(t),
		Machines: []MachineRow{}, People: []BeneficiaryRow{}, Warnings: []string{}, LookAlikes: l.LookAlikes(), Notice: LayoutNotice}
	r.HeadSeq, r.HeadHash = l.Head()
	r.Enrolled = len(l.order["M"])
	end := through.AddDate(0, 0, 1) // exclusive

	rows := map[string]*MachineRow{}
	for _, m := range l.Machines() {
		row := &MachineRow{ID: m.ID, Name: m.Name, Outputs: []Output{}, Bases: []string{}}
		seen := map[int]bool{}
		for d := f; d.Before(end); d = d.AddDate(0, 0, 1) {
			if v, ok := l.CapacityOn(m.ID, d); ok {
				if !seen[v.Version] {
					seen[v.Version] = true
					row.Bases = append(row.Bases, fmt.Sprintf("v%d from %s: %s a day on %s", v.Version, v.From, Hours(v.MinutesPerDay), WeekdayNames(v.Weekdays)))
				}
			}
			row.Available += l.Open(m.ID, d)
		}
		row.NotInService = len(seen) == 0
		rows[m.ID] = row
	}

	first := map[string]string{} // member -> first ever session day
	people := map[string]*BeneficiaryRow{}
	units := map[string]map[string]int64{}
	cumulative := map[string]bool{}
	for _, id := range l.order["S"] {
		st := l.sessions[id]
		if st.Voided != nil {
			r.Voided++
			continue
		}
		s := st.Current
		if len(st.History) > 1 {
			r.Corrected++
		}
		day := s.Start[:10]
		for _, ln := range s.Lines {
			if first[ln.Member] == "" || day < first[ln.Member] {
				first[ln.Member] = day
			}
			if day <= r.Through {
				cumulative[ln.Member] = true
			}
		}
		row := rows[s.Equipment]
		// minutes inside the period, split across the days the session spans
		ss, se, _ := span(s.Start, s.End)
		for d := dayOf(ss); d.Before(se); d = d.AddDate(0, 0, 1) {
			if d.Before(f) || !d.Before(end) {
				continue
			}
			a, b := ss, se
			if a.Before(d) {
				a = d
			}
			if next := d.AddDate(0, 0, 1); b.After(next) {
				b = next
			}
			mins := int(b.Sub(a) / time.Minute)
			row.Used += mins
			if l.Open(s.Equipment, d) == 0 {
				row.ClosedUse += mins
			}
		}
		if day < from || day > r.Through {
			continue
		}
		row.Sessions++
		r.Sessions++
		for _, ln := range s.Lines {
			row.Fees += ln.Fee
			r.Charged += ln.Fee
			if ln.Fee == 0 {
				r.FreeLines++
			}
			if units[s.Equipment] == nil {
				units[s.Equipment] = map[string]int64{}
			}
			units[s.Equipment][ln.Unit] += ln.Output
			p := people[ln.Member]
			if p == nil {
				m := l.members[ln.Member]
				p = &BeneficiaryRow{ID: m.ID, Name: m.Name, Place: m.Place}
				people[ln.Member] = p
			}
			p.Sessions++
			p.Fees += ln.Fee
		}
	}
	for _, id := range l.order["S"] {
		st := l.sessions[id]
		if st.Voided != nil || st.Current.Start[:10] > r.Through {
			continue
		}
		for _, ln := range st.Current.Lines {
			var paid int64
			for _, p := range l.payments {
				if p.Voided == nil && p.Session == id && p.Member == ln.Member && p.Date <= r.Through {
					paid += p.Amount
				}
			}
			if ln.Fee > paid {
				r.Outstanding += ln.Fee - paid
			}
		}
	}
	for _, pid := range l.order["P"] {
		p := l.payments[pid]
		if p.Voided == nil && p.Date >= from && p.Date <= r.Through {
			r.Collected += p.Amount
		}
	}

	for _, m := range l.Machines() {
		row := rows[m.ID]
		row.Utilization = Percent(int64(row.Used), int64(row.Available))
		row.Over = row.Used > row.Available
		for unit, q := range units[m.ID] {
			row.Outputs = append(row.Outputs, Output{Unit: unit, Qty: q, Text: Qty(q) + " " + unit})
		}
		sort.Slice(row.Outputs, func(i, j int) bool { return row.Outputs[i].Unit < row.Outputs[j].Unit })
		r.Available += row.Available
		r.Used += row.Used
		if row.NotInService {
			if row.Used > 0 {
				r.Warnings = append(r.Warnings, fmt.Sprintf("%s %s has sessions in this period but no capacity set for it.", m.ID, m.Name))
			}
		} else if row.Over {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s %s was used %s against %s available (%s). The capacity under Machines is set lower than the machine was really run; fix the capacity from the right date rather than reporting over 100%%.", m.ID, m.Name, Hours(row.Used), Hours(row.Available), row.Utilization))
		}
		if row.ClosedUse > 0 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s %s: %s of use fell on days it is set as closed. That use is counted, but those days add no available hours.", m.ID, m.Name, Hours(row.ClosedUse)))
		}
		if len(row.Outputs) > 1 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s %s: output was logged in %d different units; they are listed apart and never added together. If two of them are one unit spelt two ways, correct the sessions.", m.ID, m.Name, len(row.Outputs)))
		}
		r.Machines = append(r.Machines, *row)
	}
	r.Utilization = Percent(int64(r.Used), int64(r.Available))
	if len(r.Machines) == 0 {
		r.Warnings = append(r.Warnings, "No machines are set up, so there is no utilization to report.")
	}
	if r.Available == 0 && len(r.Machines) > 0 {
		r.Warnings = append(r.Warnings, "No machine has any available hours in this period, so utilization cannot be worked out (it is shown as n/a, not 0%).")
	}
	if r.Sessions == 0 {
		r.Warnings = append(r.Warnings, "No sessions are logged for this period. If the facility was used, the figures below are incomplete, not zero.")
	}

	for id, p := range people {
		p.New = first[id] >= from && first[id] <= r.Through
		if p.New {
			r.NewCount++
		}
		r.People = append(r.People, *p)
	}
	sort.Slice(r.People, func(i, j int) bool { return r.People[i].ID < r.People[j].ID })
	r.Unique = len(r.People)
	r.Cumulative = len(cumulative)
	logStart := ""
	for _, d := range first {
		if logStart == "" || d < logStart {
			logStart = d
		}
	}
	if r.NewCount > 0 && logStart >= from {
		r.Warnings = append(r.Warnings, fmt.Sprintf("The first session in this log is on %s. Use before then, such as on paper, is not in the log, so a member who used the facility before %s is counted here as new, and the count to date starts on %s. Check the new beneficiaries against your earlier records before you report them.", logStart, logStart, logStart))
	}

	nowWall := wall(now)
	for _, id := range l.order["B"] {
		b := l.bookings[id]
		day := b.Start[:10]
		if day < from || day > to {
			continue
		}
		r.Bookings.Made++
		row := rows[b.Equipment]
		switch {
		case b.Cancelled != nil:
			r.Bookings.Cancelled++
		case l.BookingUsedBy(id) != "":
			r.Bookings.Used++
			row.BookedMins += Minutes(b.Start, b.End)
		default:
			_, e, _ := span(b.Start, b.End)
			if e.Before(nowWall) {
				r.Bookings.NoShow++
				row.NoShows++
			} else {
				r.Bookings.Ahead++
			}
			row.BookedMins += Minutes(b.Start, b.End)
		}
	}
	for i := range r.Machines {
		r.Machines[i].BookedMins = rows[r.Machines[i].ID].BookedMins
		r.Machines[i].NoShows = rows[r.Machines[i].ID].NoShows
	}
	if len(r.LookAlikes) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d pair(s) of members look alike (listed beside the beneficiaries). If any pair is one business, the unique beneficiary count is too high by that many.", len(r.LookAlikes)))
	}
	if l.Broken != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("The log fails its integrity check at entry %d: %s. Do not submit these figures until the file is restored from a good copy.", l.Broken.Seq, l.Broken.Reason))
	}
	return r, nil
}

// WeekdayNames prints weekday numbers as Mon–Sat style short names.
func WeekdayNames(days []int) string {
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	out := ""
	for i, d := range days {
		if i > 0 {
			out += " "
		}
		if d >= 0 && d < 7 {
			out += names[d]
		}
	}
	return out
}

// WriteCSV writes the report as one CSV file: a header block, then one
// section per table. Amounts are pesos with two decimals and no symbol, so a
// spreadsheet reads them as numbers.
func (r Report) WriteCSV(w io.Writer) error {
	c := csv.NewWriter(w)
	peso := func(v int64) string { return fmt.Sprintf("%d.%02d", v/100, v%100) } // never negative here: fees and payments are refused below 0
	rows := [][]string{
		{"Shared Service Facility usage report"},
		{"NOTE", r.Notice},
		{"Period", r.From, r.To},
		{"Counted through", r.Through},
		{"Log head", strconv.Itoa(r.HeadSeq), r.HeadHash},
		{},
		{"Machine", "Name", "Available hours", "Used hours", "Utilization", "Used on closed days (hours)", "Sessions", "Fees charged (PHP)", "Output", "Capacity basis"},
	}
	for _, m := range r.Machines {
		out := ""
		for i, o := range m.Outputs {
			if i > 0 {
				out += "; "
			}
			out += o.Text
		}
		basis := ""
		for i, b := range m.Bases {
			if i > 0 {
				basis += "; "
			}
			basis += b
		}
		rows = append(rows, []string{m.ID, m.Name, hoursDecimal(m.Available), hoursDecimal(m.Used), m.Utilization, hoursDecimal(m.ClosedUse), strconv.Itoa(m.Sessions), peso(m.Fees), out, basis})
	}
	rows = append(rows,
		[]string{"All machines", "", hoursDecimal(r.Available), hoursDecimal(r.Used), r.Utilization},
		[]string{},
		[]string{"Unique beneficiaries", strconv.Itoa(r.Unique)},
		[]string{"New beneficiaries (first use in period)", strconv.Itoa(r.NewCount)},
		[]string{"Cumulative beneficiaries to date", strconv.Itoa(r.Cumulative)},
		[]string{"Members enrolled", strconv.Itoa(r.Enrolled)},
		[]string{"Fees charged on sessions in period (PHP)", peso(r.Charged)},
		[]string{"Fees collected, by payment date (PHP)", peso(r.Collected)},
		[]string{"Outstanding at end of period (PHP)", peso(r.Outstanding)},
		[]string{"Bookings made / used / cancelled / no-show / ahead", strconv.Itoa(r.Bookings.Made), strconv.Itoa(r.Bookings.Used), strconv.Itoa(r.Bookings.Cancelled), strconv.Itoa(r.Bookings.NoShow), strconv.Itoa(r.Bookings.Ahead)},
		[]string{},
		[]string{"Member", "Business", "Place", "Sessions", "Fees charged (PHP)", "First use in period"},
	)
	for _, p := range r.People {
		n := "no"
		if p.New {
			n = "yes"
		}
		rows = append(rows, []string{p.ID, p.Name, p.Place, strconv.Itoa(p.Sessions), peso(p.Fees), n})
	}
	for _, la := range r.LookAlikes {
		rows = append(rows, []string{"LOOK-ALIKE", la.A, la.B, la.Why})
	}
	for _, wv := range r.Warnings {
		rows = append(rows, []string{"WARNING", wv})
	}
	for _, row := range rows {
		for i, cell := range row {
			row[i] = safeCell(cell)
		}
		if err := c.Write(row); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}

// safeCell stops a member name such as "=HYPERLINK(...)" running as a
// formula when the CSV is opened in a spreadsheet.
func safeCell(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	// Any leading '-': "-2+3+cmd|..." also runs as a formula, and this CSV never writes a negative number.
	if s != "" && s[0] == '-' {
		return "'" + s
	}
	return s
}

// hoursDecimal prints minutes as hours to two decimals, halves rounded up.
func hoursDecimal(m int) string {
	h := (m*100 + 30) / 60
	return fmt.Sprintf("%d.%02d", h/100, h%100)
}
