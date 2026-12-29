package ssf

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// MaxSpan is the longest a single booking or session may run. A kiln firing
// with cooling can take two days; a week is a typing error.
const MaxSpan = 7 * 24 * time.Hour

// LogSlack is how far past the moment of recording a session may end. A
// session is logged after it has run; an operator who rounds the end time up
// should not be refused, but a session that ends tomorrow has not happened.
const LogSlack = time.Hour

// Stamp is when a later entry acted on an earlier one, and why.
type Stamp struct {
	Seq      int       `json:"seq"`
	Recorded time.Time `json:"recorded"`
	Reason   string    `json:"reason"`
}

// MemberState is a member as it stands, with how many times it was corrected.
type MemberState struct {
	Member
	Seq      int       `json:"seq"`
	Recorded time.Time `json:"recorded"`
	Versions int       `json:"versions"`
}

// BookingState is a booking and what became of it.
type BookingState struct {
	Booking
	Seq       int       `json:"seq"`
	Recorded  time.Time `json:"recorded"`
	Cancelled *Stamp    `json:"cancelled,omitempty"`

	start, end time.Time // parsed once at apply, so a clash check need not parse every booking again
}

// SessionVersion is one recorded version of a session.
type SessionVersion struct {
	Session
	Seq      int       `json:"seq"`
	Recorded time.Time `json:"recorded"`
	Reason   string    `json:"reason,omitempty"`
}

// SessionState is a session's current version and every version before it.
type SessionState struct {
	Current SessionVersion   `json:"current"`
	History []SessionVersion `json:"history"` // oldest first, the current one last
	Voided  *Stamp           `json:"voided,omitempty"`

	start, end time.Time // the current version's span, parsed once at apply
}

// PaymentState is a payment and whether it was voided.
type PaymentState struct {
	Payment
	Seq      int       `json:"seq"`
	Recorded time.Time `json:"recorded"`
	Voided   *Stamp    `json:"voided,omitempty"`
}

// Ledger is the state replayed from the log. Nothing in it is stored: every
// figure is worked out again from the entries each time the file is opened.
type Ledger struct {
	Entries []Entry `json:"-"`
	Broken  *Break  `json:"-"`

	members   map[string]*MemberState
	equipment map[string][]Equipment // versions in the order recorded
	bookings  map[string]*BookingState
	sessions  map[string]*SessionState
	payments  map[string]*PaymentState
	order     map[string][]string // kind prefix -> ids in order first recorded
}

// New is an empty ledger.
func New() *Ledger {
	return &Ledger{
		members:   map[string]*MemberState{},
		equipment: map[string][]Equipment{},
		bookings:  map[string]*BookingState{},
		sessions:  map[string]*SessionState{},
		payments:  map[string]*PaymentState{},
		order:     map[string][]string{},
	}
}

// Replay rebuilds the ledger from a log. An entry that does not make sense
// against what came before it stops the replay: a log that cannot be replayed
// is damaged, and opening it as if it were fine would hide that.
func Replay(entries []Entry) (*Ledger, error) {
	l := New()
	l.Broken = Verify(entries)
	for i, e := range entries {
		if err := l.apply(e); err != nil {
			return nil, fmt.Errorf("entry %d (%s) cannot be replayed: %w", i+1, e.Kind, err)
		}
		l.Entries = append(l.Entries, e)
	}
	return l, nil
}

// Head is the last entry's number and hash. Printed on a report, it lets
// anyone later check that the log has not been rewritten since.
func (l *Ledger) Head() (int, string) {
	if len(l.Entries) == 0 {
		return 0, ""
	}
	last := l.Entries[len(l.Entries)-1]
	return last.Seq, last.Hash
}

// commit hashes, applies and appends one entry. Nothing is appended if the
// entry does not apply.
func (l *Ledger) commit(e Entry, now time.Time) (Entry, error) {
	if l.Broken != nil {
		return Entry{}, fmt.Errorf("the log fails its integrity check at entry %d (%s); nothing more can be added until the file is restored from a good copy", l.Broken.Seq, l.Broken.Reason)
	}
	e.V = EntryVersion
	e.Seq = len(l.Entries) + 1
	e.Recorded = now.Truncate(time.Second)
	_, e.Prev = l.Head()
	h, err := ComputeHash(e)
	if err != nil {
		return Entry{}, err
	}
	e.Hash = h
	if err := l.apply(e); err != nil {
		return Entry{}, err
	}
	l.Entries = append(l.Entries, e)
	return e, nil
}

// Key folds case, spaces and punctuation away, so "Sta. Ana Weavers",
// "sta ana weavers" and "StaAna-Weavers" are one name.
func Key(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// digits keeps only the digits of a phone number, without a leading 63 or 0,
// so "0917 123 4567" and "+63 917-123-4567" compare equal.
func digits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if strings.HasPrefix(d, "63") && len(d) == 12 {
		d = d[2:]
	}
	return strings.TrimPrefix(d, "0")
}

// ---------- dates and times ----------

const (
	dayLayout   = "2006-01-02"
	clockLayout = "2006-01-02T15:04"
)

// ParseDay reads a calendar date. Wall-clock arithmetic is done in UTC so no
// daylight-saving rule can shift a day.
func ParseDay(s string) (time.Time, error) {
	t, err := time.ParseInLocation(dayLayout, strings.TrimSpace(s), time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date (YYYY-MM-DD)", s)
	}
	return t, nil
}

// ParseClock reads a date and time of day as typed at the facility.
func ParseClock(s string) (time.Time, error) {
	t, err := time.ParseInLocation(clockLayout, strings.TrimSpace(s), time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date and time (YYYY-MM-DDTHH:MM)", s)
	}
	return t, nil
}

// wall turns a moment into the facility's wall clock in the same UTC frame
// as ParseClock, using the zone the moment carries.
func wall(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// Today is the calendar date of a moment in its own zone.
func Today(now time.Time) string { return now.Format(dayLayout) }

func span(start, end string) (time.Time, time.Time, error) {
	s, err := ParseClock(start)
	if err != nil {
		return s, s, fmt.Errorf("start: %w", err)
	}
	e, err := ParseClock(end)
	if err != nil {
		return s, e, fmt.Errorf("end: %w", err)
	}
	if !e.After(s) {
		return s, e, fmt.Errorf("it ends at %s, which is not after it starts at %s", end, start)
	}
	if e.Sub(s) > MaxSpan {
		return s, e, fmt.Errorf("it runs %s, longer than the seven days one entry may cover; check the dates", Hours(int(e.Sub(s).Minutes())))
	}
	return s, e, nil
}

// Minutes is the length of a session or booking in whole minutes.
func Minutes(start, end string) int {
	s, e, err := span(start, end)
	if err != nil {
		return 0
	}
	return int(e.Sub(s) / time.Minute)
}

// ---------- reads ----------

// Members lists members in the order they joined the ledger.
func (l *Ledger) Members() []MemberState {
	out := []MemberState{}
	for _, id := range l.order["M"] {
		out = append(out, *l.members[id])
	}
	return out
}

// Member finds one member.
func (l *Ledger) Member(id string) (MemberState, bool) {
	m, ok := l.members[id]
	if !ok {
		return MemberState{}, false
	}
	return *m, true
}

// Machines lists each machine's latest version, in the order put in service.
func (l *Ledger) Machines() []Equipment {
	out := []Equipment{}
	for _, id := range l.order["E"] {
		v := l.equipment[id]
		out = append(out, v[len(v)-1])
	}
	return out
}

// Versions lists every version of one machine, in the order recorded.
func (l *Ledger) Versions(id string) []Equipment {
	return append([]Equipment{}, l.equipment[id]...)
}

// CapacityOn is the version of a machine that governs one day: of the
// versions whose From is on or before the day, the one with the latest From;
// two versions from the same day resolve to the later version number. The
// order the versions were recorded in therefore cannot change the answer.
func (l *Ledger) CapacityOn(id string, day time.Time) (Equipment, bool) {
	var best Equipment
	found := false
	for _, v := range l.equipment[id] {
		from, err := ParseDay(v.From)
		if err != nil || from.After(day) {
			continue
		}
		if !found || v.From > best.From || (v.From == best.From && v.Version > best.Version) {
			best, found = v, true
		}
	}
	return best, found
}

// Open reports whether a machine is scheduled to run on a day, and for how
// many minutes.
func (l *Ledger) Open(id string, day time.Time) int {
	v, ok := l.CapacityOn(id, day)
	if !ok {
		return 0
	}
	for _, w := range v.Weekdays {
		if int(day.Weekday()) == w {
			return v.MinutesPerDay
		}
	}
	return 0
}

// Bookings lists bookings in the order made.
func (l *Ledger) Bookings() []BookingState {
	out := []BookingState{}
	for _, id := range l.order["B"] {
		out = append(out, *l.bookings[id])
	}
	return out
}

// Sessions lists sessions in the order first recorded, voided ones included.
func (l *Ledger) Sessions() []SessionState {
	out := []SessionState{}
	for _, id := range l.order["S"] {
		out = append(out, *l.sessions[id])
	}
	return out
}

// Session finds one session.
func (l *Ledger) Session(id string) (SessionState, bool) {
	s, ok := l.sessions[id]
	if !ok {
		return SessionState{}, false
	}
	return *s, true
}

// Payments lists payments in the order recorded, voided ones included.
func (l *Ledger) Payments() []PaymentState {
	out := []PaymentState{}
	for _, id := range l.order["P"] {
		out = append(out, *l.payments[id])
	}
	return out
}

// Paid is what a member has paid, net of voided payments, against one session.
func (l *Ledger) Paid(session, member string) int64 {
	var total int64
	for _, p := range l.payments {
		if p.Voided == nil && p.Session == session && p.Member == member {
			total += p.Amount
		}
	}
	return total
}

// BookingUsedBy names the live session that used a booking, if any.
func (l *Ledger) BookingUsedBy(id string) string {
	for _, sid := range l.order["S"] {
		s := l.sessions[sid]
		if s.Voided == nil && s.Current.Booking == id {
			return sid
		}
	}
	return ""
}

// NextID is the identifier the next new record of a kind will get.
func (l *Ledger) NextID(prefix string) string {
	return fmt.Sprintf("%s-%03d", prefix, len(l.order[prefix])+1)
}

func (l *Ledger) remember(prefix, id string) { l.order[prefix] = append(l.order[prefix], id) }

// LookAlike is a pair of members that may be one business entered twice.
type LookAlike struct {
	A   string `json:"a"`
	B   string `json:"b"`
	Why string `json:"why"`
}

// LookAlikes finds members that may be the same business: the same name once
// case, spaces and punctuation are folded away, or the same phone number.
func (l *Ledger) LookAlikes() []LookAlike {
	out := []LookAlike{}
	ids := l.order["M"]
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			a, b := l.members[ids[i]], l.members[ids[j]]
			if ka := Key(a.Name); ka != "" && ka == Key(b.Name) {
				out = append(out, LookAlike{a.ID, b.ID, fmt.Sprintf("same name: %q and %q", a.Name, b.Name)})
			} else if da := digits(a.Phone); len(da) >= 7 && da == digits(b.Phone) {
				out = append(out, LookAlike{a.ID, b.ID, fmt.Sprintf("same phone: %s and %s", a.Phone, b.Phone)})
			}
		}
	}
	return out
}

// similar lists existing members that a new member's details would look like.
func (l *Ledger) similar(m Member) []string {
	var out []string
	for _, id := range l.order["M"] {
		o := l.members[id]
		if o.ID == m.ID {
			continue
		}
		if k := Key(m.Name); k != "" && k == Key(o.Name) {
			out = append(out, fmt.Sprintf("%s %q has the same name", o.ID, o.Name))
		} else if d := digits(m.Phone); len(d) >= 7 && d == digits(o.Phone) {
			out = append(out, fmt.Sprintf("%s %q has the same phone number", o.ID, o.Name))
		}
	}
	return out
}

var errNoReason = errors.New("say why this correction is being made")
