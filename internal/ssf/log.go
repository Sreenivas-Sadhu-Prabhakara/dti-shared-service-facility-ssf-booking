package ssf

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// EntryVersion tags the canonical form an entry is hashed under. A later
// release that adds a field gives new entries a new tag and keeps hashing the
// old ones under this one, so an old chain does not read as broken.
const EntryVersion = "ssf-ledger-entry-v1"

// Kinds of entry. Everything the ledger knows is one of these, appended in
// order; nothing is ever edited or deleted.
const (
	KindMember        = "member"         // a member MSME joins, or its details are corrected
	KindEquipment     = "equipment"      // a machine is put in service, or its capacity or rate changes from a date
	KindBooking       = "booking"        // a member reserves a slot
	KindBookingCancel = "booking-cancel" // the reservation is called off
	KindSession       = "session"        // a machine was used
	KindSessionFix    = "session-fix"    // a session was recorded wrongly; this version replaces it, the original stays
	KindSessionVoid   = "session-void"   // a session should never have been recorded
	KindPayment       = "payment"        // a member paid a usage fee
	KindPaymentVoid   = "payment-void"   // a payment was recorded in error
)

// Member is a beneficiary MSME. A later entry with the same ID corrects it.
type Member struct {
	ID      string `json:"id"`
	Name    string `json:"name"`              // the business, as the member writes it
	Contact string `json:"contact,omitempty"` // the person
	Phone   string `json:"phone,omitempty"`
	Place   string `json:"place,omitempty"` // barangay or town
	Joined  string `json:"joined"`          // date the member was enrolled, as stated
}

// Equipment is one machine at one version. Capacity is what the cooperator
// says the machine can be run for: so many minutes on each of the listed
// weekdays. A new version applies from its own date onward and never rewrites
// days before it.
type Equipment struct {
	ID            string `json:"id"`
	Version       int    `json:"version"`
	Name          string `json:"name"`
	MinutesPerDay int    `json:"minutesPerDay"`
	Weekdays      []int  `json:"weekdays"`    // 0 Sunday .. 6 Saturday
	RatePerHour   int64  `json:"ratePerHour"` // centavos; 0 means the cooperator set no hourly rate
	From          string `json:"from"`        // first day this version applies
	Note          string `json:"note,omitempty"`
}

// Booking is a reserved slot on one machine.
type Booking struct {
	ID        string `json:"id"`
	Equipment string `json:"equipment"`
	Member    string `json:"member"`
	Start     string `json:"start"` // 2006-01-02T15:04, local wall clock
	End       string `json:"end"`
	Note      string `json:"note,omitempty"`
}

// Line is one member's share of a session: what they made and what they owe.
// A shared kiln firing has one session and a line per member.
type Line struct {
	Member string `json:"member"`
	Output int64  `json:"output"` // thousandths of Unit
	Unit   string `json:"unit"`
	Fee    int64  `json:"fee"`   // centavos charged for this use
	Basis  string `json:"basis"` // how the fee was arrived at, in the operator's words or "rate"
}

// Session is one run of one machine.
type Session struct {
	ID        string `json:"id"`
	Equipment string `json:"equipment"`
	Booking   string `json:"booking,omitempty"`
	Operator  string `json:"operator"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Lines     []Line `json:"lines"`
	Note      string `json:"note,omitempty"`
}

// Payment is money a member paid against one session.
type Payment struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	Member  string `json:"member"`
	Amount  int64  `json:"amount"`  // centavos
	Date    string `json:"date"`    // the day it was paid, as stated
	Receipt string `json:"receipt"` // the cooperator's own receipt number
}

// Void takes a booking, a session or a payment out, with the reason kept.
type Void struct {
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// Entry is one line of the log.
type Entry struct {
	V         string     `json:"v"`
	Seq       int        `json:"seq"`
	Kind      string     `json:"kind"`
	Recorded  time.Time  `json:"recorded"` // the tool's own clock when the entry was written
	Member    *Member    `json:"member,omitempty"`
	Equipment *Equipment `json:"equipment,omitempty"`
	Booking   *Booking   `json:"booking,omitempty"`
	Session   *Session   `json:"session,omitempty"`
	Payment   *Payment   `json:"payment,omitempty"`
	Void      *Void      `json:"void,omitempty"`
	Reason    string     `json:"reason,omitempty"` // why a correction was made
	Prev      string     `json:"prev"`
	Hash      string     `json:"hash"`
}

// ComputeHash is the entry's hash: SHA-256 over the previous hash and the
// entry's own canonical JSON with the hash field left empty.
func ComputeHash(e Entry) (string, error) {
	if e.V != EntryVersion {
		return "", fmt.Errorf("entry %d has version %q, which this release cannot verify", e.Seq, e.V)
	}
	e.Hash = ""
	raw, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	sum.Write([]byte(e.Prev))
	sum.Write([]byte{'\n'})
	sum.Write(raw)
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// Break says where a chain stops verifying.
type Break struct {
	Index  int    `json:"index"` // position in the file, from 0
	Seq    int    `json:"seq"`
	Reason string `json:"reason"`
}

// Verify re-walks the chain from the first entry and returns the first place
// it breaks, or nil when every entry hashes to what it says and links to the
// one before it.
func Verify(entries []Entry) *Break {
	prev := ""
	for i, e := range entries {
		if e.Seq != i+1 {
			return &Break{Index: i, Seq: e.Seq, Reason: fmt.Sprintf("the entry at position %d says it is number %d", i+1, e.Seq)}
		}
		if e.Prev != prev {
			return &Break{Index: i, Seq: e.Seq, Reason: "it does not link to the entry before it"}
		}
		h, err := ComputeHash(e)
		if err != nil {
			return &Break{Index: i, Seq: e.Seq, Reason: err.Error()}
		}
		if h != e.Hash {
			return &Break{Index: i, Seq: e.Seq, Reason: "its content no longer matches its hash: it was changed after it was written"}
		}
		prev = e.Hash
	}
	return nil
}
