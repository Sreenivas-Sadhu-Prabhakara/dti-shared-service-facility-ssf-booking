package ssf

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// apply checks one entry against the state so far and folds it in. The same
// checks run when an entry is first written and every time the log is
// replayed, so a hand-edited file that breaks a rule will not open. It never
// changes the entry: the entry was hashed before it got here.
func (l *Ledger) apply(e Entry) error {
	if e.Seq != len(l.Entries)+1 {
		return fmt.Errorf("it is numbered %d but follows entry %d", e.Seq, len(l.Entries))
	}
	switch e.Kind {
	case KindMember:
		return l.applyMember(e)
	case KindEquipment:
		return l.applyEquipment(e)
	case KindBooking:
		return l.applyBooking(e)
	case KindBookingCancel:
		return l.applyBookingCancel(e)
	case KindSession, KindSessionFix:
		return l.applySession(e)
	case KindSessionVoid:
		return l.applySessionVoid(e)
	case KindPayment:
		return l.applyPayment(e)
	case KindPaymentVoid:
		return l.applyPaymentVoid(e)
	}
	return fmt.Errorf("%q is not a kind of entry this release knows", e.Kind)
}

func recordedDay(e Entry) time.Time {
	d, _ := ParseDay(e.Recorded.Format(dayLayout))
	return d
}

func (l *Ledger) applyMember(e Entry) error {
	m := e.Member
	if m == nil {
		return errors.New("a member entry carries no member")
	}
	if strings.TrimSpace(m.ID) == "" {
		return errors.New("a member needs an ID")
	}
	if strings.TrimSpace(m.Name) == "" {
		return errors.New("give the member's business name")
	}
	joined, err := ParseDay(m.Joined)
	if err != nil {
		return fmt.Errorf("date joined: %w", err)
	}
	if joined.After(recordedDay(e)) {
		return fmt.Errorf("the member is said to join on %s, after today (%s)", m.Joined, Today(e.Recorded))
	}
	old, exists := l.members[m.ID]
	if exists && strings.TrimSpace(e.Reason) == "" {
		return errNoReason
	}
	state := &MemberState{Member: *m, Seq: e.Seq, Recorded: e.Recorded, Versions: 1}
	if exists {
		state.Versions = old.Versions + 1
	} else {
		l.remember("M", m.ID)
	}
	l.members[m.ID] = state
	return nil
}

func (l *Ledger) applyEquipment(e Entry) error {
	q := e.Equipment
	if q == nil {
		return errors.New("an equipment entry carries no equipment")
	}
	if strings.TrimSpace(q.ID) == "" {
		return errors.New("a machine needs an ID")
	}
	if strings.TrimSpace(q.Name) == "" {
		return errors.New("give the machine a name")
	}
	if q.MinutesPerDay < 1 || q.MinutesPerDay > 24*60 {
		return fmt.Errorf("hours available per day must be more than 0 and at most 24 (got %s)", Hours(q.MinutesPerDay))
	}
	if len(q.Weekdays) == 0 {
		return errors.New("pick at least one day of the week the machine is available")
	}
	seen := map[int]bool{}
	for _, w := range q.Weekdays {
		if w < 0 || w > 6 || seen[w] {
			return fmt.Errorf("weekday %d is not one of 0 (Sunday) to 6 (Saturday), or is listed twice", w)
		}
		seen[w] = true
	}
	if q.RatePerHour < 0 {
		return errors.New("a rate cannot be negative")
	}
	if _, err := ParseDay(q.From); err != nil {
		return fmt.Errorf("in service from: %w", err)
	}
	prev := l.equipment[q.ID]
	if q.Version != len(prev)+1 {
		return fmt.Errorf("machine %s is at version %d, so the next is %d, not %d", q.ID, len(prev), len(prev)+1, q.Version)
	}
	if len(prev) > 0 && strings.TrimSpace(e.Reason) == "" {
		return errors.New("say why the machine's capacity or rate is changing")
	}
	if !sort.IntsAreSorted(q.Weekdays) {
		return errors.New("weekdays must be listed in order")
	}
	if len(prev) == 0 {
		l.remember("E", q.ID)
	}
	l.equipment[q.ID] = append(prev, *q)
	return nil
}

// clash names the first live booking on the same machine that overlaps.
func (l *Ledger) bookingClash(b Booking) string {
	s, e, _ := span(b.Start, b.End)
	for _, id := range l.order["B"] {
		o := l.bookings[id]
		if o.ID == b.ID || o.Cancelled != nil || o.Equipment != b.Equipment {
			continue
		}
		if s.Before(o.end) && o.start.Before(e) {
			name := o.Member
			if m, ok := l.members[o.Member]; ok {
				name = m.Name
			}
			return fmt.Sprintf("%s already holds %s to %s for %s", o.ID, o.Start, o.End, name)
		}
	}
	return ""
}

func (l *Ledger) applyBooking(e Entry) error {
	b := e.Booking
	if b == nil {
		return errors.New("a booking entry carries no booking")
	}
	if b.ID == "" {
		return errors.New("a booking needs an ID")
	}
	if _, dup := l.bookings[b.ID]; dup {
		return fmt.Errorf("booking %s already exists", b.ID)
	}
	if _, ok := l.equipment[b.Equipment]; !ok {
		return fmt.Errorf("there is no machine %q", b.Equipment)
	}
	if _, ok := l.members[b.Member]; !ok {
		return fmt.Errorf("there is no member %q", b.Member)
	}
	start, end, err := span(b.Start, b.End)
	if err != nil {
		return fmt.Errorf("booking: %w", err)
	}
	if c := l.bookingClash(*b); c != "" {
		return fmt.Errorf("that slot clashes: %s", c)
	}
	l.bookings[b.ID] = &BookingState{Booking: *b, Seq: e.Seq, Recorded: e.Recorded, start: start, end: end}
	l.remember("B", b.ID)
	return nil
}

func (l *Ledger) applyBookingCancel(e Entry) error {
	if e.Void == nil {
		return errors.New("a cancellation names no booking")
	}
	b, ok := l.bookings[e.Void.Target]
	if !ok {
		return fmt.Errorf("there is no booking %q", e.Void.Target)
	}
	if b.Cancelled != nil {
		return fmt.Errorf("booking %s was already cancelled at entry %d", b.ID, b.Cancelled.Seq)
	}
	if used := l.BookingUsedBy(b.ID); used != "" {
		return fmt.Errorf("booking %s was used by session %s; correct or void that session instead", b.ID, used)
	}
	if strings.TrimSpace(e.Void.Reason) == "" {
		return errors.New("say why the booking is cancelled")
	}
	b.Cancelled = &Stamp{Seq: e.Seq, Recorded: e.Recorded, Reason: e.Void.Reason}
	return nil
}

func (l *Ledger) checkSession(s *Session, recorded time.Time) error {
	if strings.TrimSpace(s.Operator) == "" {
		return errors.New("name the operator who ran the machine")
	}
	if _, ok := l.equipment[s.Equipment]; !ok {
		return fmt.Errorf("there is no machine %q", s.Equipment)
	}
	start, end, err := span(s.Start, s.End)
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	if end.After(wall(recorded).Add(LogSlack)) {
		return fmt.Errorf("the session ends at %s, after the time it is being recorded (%s); log a session once it has run, and book future slots under Bookings", s.End, recorded.Format(clockLayout))
	}
	if _, ok := l.CapacityOn(s.Equipment, time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)); !ok {
		first := l.equipment[s.Equipment][0].From
		for _, v := range l.equipment[s.Equipment] {
			if v.From < first {
				first = v.From
			}
		}
		return fmt.Errorf("machine %s is in service from %s, after this session starts", s.Equipment, first)
	}
	if s.Booking != "" {
		b, ok := l.bookings[s.Booking]
		if !ok {
			return fmt.Errorf("there is no booking %q", s.Booking)
		}
		if b.Cancelled != nil {
			return fmt.Errorf("booking %s was cancelled", s.Booking)
		}
		if b.Equipment != s.Equipment {
			return fmt.Errorf("booking %s is for machine %s, not %s", s.Booking, b.Equipment, s.Equipment)
		}
		if other := l.BookingUsedBy(s.Booking); other != "" && other != s.ID {
			return fmt.Errorf("booking %s was already used by session %s", s.Booking, other)
		}
	}
	if len(s.Lines) == 0 {
		return errors.New("a session needs at least one member who used the machine")
	}
	seen := map[string]bool{}
	for i := range s.Lines {
		ln := s.Lines[i]
		if _, ok := l.members[ln.Member]; !ok {
			return fmt.Errorf("there is no member %q", ln.Member)
		}
		if seen[ln.Member] {
			return fmt.Errorf("member %s is on this session twice; put their output and fee on one line", ln.Member)
		}
		seen[ln.Member] = true
		if strings.TrimSpace(ln.Unit) == "" {
			return fmt.Errorf("member %s: say what the output is counted in (pieces, kg, metres)", ln.Member)
		}
		if ln.Output < 0 || ln.Fee < 0 {
			return fmt.Errorf("member %s: output and fee cannot be negative", ln.Member)
		}
		if strings.TrimSpace(ln.Basis) == "" {
			return fmt.Errorf("member %s: say how the fee was set (the machine's rate, a per-piece price, free use)", ln.Member)
		}
	}
	for _, id := range l.order["S"] {
		o := l.sessions[id]
		if o.Current.ID == s.ID || o.Voided != nil || o.Current.Equipment != s.Equipment {
			continue
		}
		if start.Before(o.end) && o.start.Before(end) {
			return fmt.Errorf("machine %s was already logged as running %s to %s in session %s; one machine runs one session at a time (put several members on one session for a shared run)", s.Equipment, o.Current.Start, o.Current.End, o.Current.ID)
		}
	}
	return nil
}

func (l *Ledger) applySession(e Entry) error {
	s := e.Session
	if s == nil {
		return errors.New("a session entry carries no session")
	}
	if s.ID == "" {
		return errors.New("a session needs an ID")
	}
	old, exists := l.sessions[s.ID]
	if e.Kind == KindSession && exists {
		return fmt.Errorf("session %s already exists; a change is a correction", s.ID)
	}
	if e.Kind == KindSessionFix {
		if !exists {
			return fmt.Errorf("there is no session %q to correct", s.ID)
		}
		if old.Voided != nil {
			return fmt.Errorf("session %s was voided at entry %d", s.ID, old.Voided.Seq)
		}
		if strings.TrimSpace(e.Reason) == "" {
			return errNoReason
		}
	}
	if err := l.checkSession(s, e.Recorded); err != nil {
		return err
	}
	if exists {
		// A correction must not leave payments stranded on a line it removes
		// or make a member owe less than they have already paid.
		var stranded []string
		for _, pid := range l.order["P"] {
			p := l.payments[pid]
			if p.Voided != nil || p.Session != s.ID {
				continue
			}
			var fee int64 = -1
			for _, ln := range s.Lines {
				if ln.Member == p.Member {
					fee = ln.Fee
				}
			}
			if fee < 0 {
				stranded = append(stranded, fmt.Sprintf("%s (%s from %s) is for a member this correction removes", p.ID, Pesos(p.Amount), p.Member))
			} else if paid := l.Paid(s.ID, p.Member); paid > fee {
				stranded = append(stranded, fmt.Sprintf("%s: %s has paid %s, more than the corrected fee %s", p.ID, p.Member, Pesos(paid), Pesos(fee)))
			}
		}
		if len(stranded) > 0 {
			return fmt.Errorf("void these payments first, then correct the session: %s", strings.Join(dedupe(stranded), "; "))
		}
	}
	v := SessionVersion{Session: *s, Seq: e.Seq, Recorded: e.Recorded, Reason: e.Reason}
	start, end, _ := span(s.Start, s.End) // checked above
	if exists {
		old.Current = v
		old.History = append(old.History, v)
		old.start, old.end = start, end
		return nil
	}
	l.sessions[s.ID] = &SessionState{Current: v, History: []SessionVersion{v}, start: start, end: end}
	l.remember("S", s.ID)
	return nil
}

func dedupe(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (l *Ledger) applySessionVoid(e Entry) error {
	if e.Void == nil {
		return errors.New("a void names no session")
	}
	s, ok := l.sessions[e.Void.Target]
	if !ok {
		return fmt.Errorf("there is no session %q", e.Void.Target)
	}
	if s.Voided != nil {
		return fmt.Errorf("session %s was already voided at entry %d", s.Current.ID, s.Voided.Seq)
	}
	if strings.TrimSpace(e.Void.Reason) == "" {
		return errors.New("say why the session is voided")
	}
	var live []string
	for _, pid := range l.order["P"] {
		p := l.payments[pid]
		if p.Voided == nil && p.Session == s.Current.ID {
			live = append(live, p.ID)
		}
	}
	if len(live) > 0 {
		return fmt.Errorf("session %s has payments %s; void them first (or refund them), then void the session", s.Current.ID, strings.Join(live, ", "))
	}
	s.Voided = &Stamp{Seq: e.Seq, Recorded: e.Recorded, Reason: e.Void.Reason}
	return nil
}

func (l *Ledger) applyPayment(e Entry) error {
	p := e.Payment
	if p == nil {
		return errors.New("a payment entry carries no payment")
	}
	if p.ID == "" {
		return errors.New("a payment needs an ID")
	}
	if _, dup := l.payments[p.ID]; dup {
		return fmt.Errorf("payment %s already exists", p.ID)
	}
	s, ok := l.sessions[p.Session]
	if !ok {
		return fmt.Errorf("there is no session %q", p.Session)
	}
	if s.Voided != nil {
		return fmt.Errorf("session %s was voided", p.Session)
	}
	var fee int64 = -1
	for _, ln := range s.Current.Lines {
		if ln.Member == p.Member {
			fee = ln.Fee
		}
	}
	if fee < 0 {
		return fmt.Errorf("member %s is not on session %s", p.Member, p.Session)
	}
	if p.Amount <= 0 {
		return errors.New("a payment must be more than ₱0.00")
	}
	if due := fee - l.Paid(p.Session, p.Member); p.Amount > due {
		return fmt.Errorf("%s is more than the %s still owed on session %s by %s", Pesos(p.Amount), Pesos(due), p.Session, p.Member)
	}
	day, err := ParseDay(p.Date)
	if err != nil {
		return fmt.Errorf("date paid: %w", err)
	}
	if day.After(recordedDay(e)) {
		return fmt.Errorf("the payment is dated %s, after today (%s)", p.Date, Today(e.Recorded))
	}
	if strings.TrimSpace(p.Receipt) == "" {
		return errors.New("give the receipt number the cooperator issued")
	}
	for _, o := range l.payments {
		if o.Voided == nil && Key(o.Receipt) == Key(p.Receipt) {
			return fmt.Errorf("receipt %q is already recorded as payment %s; a receipt is entered once", p.Receipt, o.ID)
		}
	}
	l.payments[p.ID] = &PaymentState{Payment: *p, Seq: e.Seq, Recorded: e.Recorded}
	l.remember("P", p.ID)
	return nil
}

func (l *Ledger) applyPaymentVoid(e Entry) error {
	if e.Void == nil {
		return errors.New("a void names no payment")
	}
	p, ok := l.payments[e.Void.Target]
	if !ok {
		return fmt.Errorf("there is no payment %q", e.Void.Target)
	}
	if p.Voided != nil {
		return fmt.Errorf("payment %s was already voided at entry %d", p.ID, p.Voided.Seq)
	}
	if strings.TrimSpace(e.Void.Reason) == "" {
		return errors.New("say why the payment is voided")
	}
	p.Voided = &Stamp{Seq: e.Seq, Recorded: e.Recorded, Reason: e.Void.Reason}
	return nil
}
