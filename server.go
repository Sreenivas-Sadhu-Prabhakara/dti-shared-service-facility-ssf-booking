package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/dti-shared-service-facility-ssf-booking/internal/ssf"
)

// maxBodyBytes caps every request body; the interface never sends much.
const maxBodyBytes = 1 << 20

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin on the loopback address; nothing leaves it.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time // the tool's clock; tests replace it
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	// Members' names, phones and payments are in here. A page open in another
	// tab must not read them or post changes, whether by sending a form to
	// this address or by pointing its own domain name at it.
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	if host != "localhost" && net.ParseIP(strings.Trim(host, "[]")) == nil {
		writeError(w, http.StatusForbidden, errors.New("open this tool by its own address, such as http://127.0.0.1:8080"))
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		writeError(w, http.StatusForbidden, errors.New("requests from other sites are refused"))
		return
	}
	if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, errors.New("send JSON"))
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/report", s.handleReport)
	s.mux.HandleFunc("GET /api/report.csv", s.handleReportCSV)
	s.mux.HandleFunc("GET /api/fee", s.handleFee)
	s.mux.HandleFunc("GET /api/verify", s.handleVerify)

	s.mux.HandleFunc("POST /api/member", post(s, func(l *ssf.Ledger, in ssf.MemberInput, now time.Time) (ssf.Entry, error) { return l.AddMember(in, now) }))
	s.mux.HandleFunc("POST /api/equipment", post(s, func(l *ssf.Ledger, in ssf.EquipmentInput, now time.Time) (ssf.Entry, error) {
		return l.AddEquipment(in, now)
	}))
	s.mux.HandleFunc("POST /api/booking", post(s, func(l *ssf.Ledger, in ssf.BookingInput, now time.Time) (ssf.Entry, error) { return l.Book(in, now) }))
	s.mux.HandleFunc("POST /api/booking-cancel", post(s, func(l *ssf.Ledger, in ssf.VoidInput, now time.Time) (ssf.Entry, error) {
		return l.CancelBooking(in, now)
	}))
	s.mux.HandleFunc("POST /api/session", post(s, func(l *ssf.Ledger, in ssf.SessionInput, now time.Time) (ssf.Entry, error) {
		return l.LogSession(in, now)
	}))
	s.mux.HandleFunc("POST /api/session-void", post(s, func(l *ssf.Ledger, in ssf.VoidInput, now time.Time) (ssf.Entry, error) { return l.VoidSession(in, now) }))
	s.mux.HandleFunc("POST /api/payment", post(s, func(l *ssf.Ledger, in ssf.PaymentInput, now time.Time) (ssf.Entry, error) { return l.Pay(in, now) }))
	s.mux.HandleFunc("POST /api/payment-void", post(s, func(l *ssf.Ledger, in ssf.VoidInput, now time.Time) (ssf.Entry, error) { return l.VoidPayment(in, now) }))
}

// post decodes one input, runs one command against the store and answers
// with the entry written. A look-alike refusal answers 409 so the page can
// offer the "different business" tick.
func post[T any](s *Server, run func(*ssf.Ledger, T, time.Time) (ssf.Entry, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in T
		if err := decodeBody(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		var saved ssf.Entry
		err := s.store.Write(func(l *ssf.Ledger) error {
			var err error
			saved, err = run(l, in, s.now())
			return err
		})
		var la *ssf.LookAlikeError
		switch {
		case errors.As(err, &la):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "lookAlike": la.Matches})
		case err != nil:
			writeError(w, http.StatusBadRequest, err)
		default:
			writeJSON(w, http.StatusOK, saved)
		}
	}
}

// ---------- reads ----------

type bookingView struct {
	ssf.BookingState
	MemberName  string `json:"memberName"`
	MachineName string `json:"machineName"`
	Minutes     int    `json:"minutes"`
	Status      string `json:"status"` // upcoming, under way, used, no-show, cancelled
	UsedBy      string `json:"usedBy,omitempty"`
}

type sessionView struct {
	ssf.SessionState
	MachineName string            `json:"machineName"`
	Minutes     int               `json:"minutes"`
	Names       map[string]string `json:"names"`
	Paid        map[string]int64  `json:"paid"`
}

type machineView struct {
	ssf.Equipment
	Versions []ssf.Equipment `json:"versions"`
}

type stateResponse struct {
	Today       string             `json:"today"`
	Now         string             `json:"now"`
	DataFile    string             `json:"dataFile"`
	Members     []ssf.MemberState  `json:"members"`
	Machines    []machineView      `json:"machines"`
	Bookings    []bookingView      `json:"bookings"`
	Sessions    []sessionView      `json:"sessions"`
	Payments    []ssf.PaymentState `json:"payments"`
	Outstanding []ssf.Owing        `json:"outstanding"`
	LookAlikes  []ssf.LookAlike    `json:"lookAlikes"`
	Entries     int                `json:"entries"`
	HeadHash    string             `json:"headHash"`
	Broken      *ssf.Break         `json:"broken"`
}

func (s *Server) handleState(w http.ResponseWriter, _ *http.Request) {
	now := s.now()
	nowClock := now.Format("2006-01-02T15:04")
	out := stateResponse{Today: ssf.Today(now), Now: nowClock, DataFile: s.store.Path()}
	s.store.Read(func(l *ssf.Ledger) {
		names := map[string]string{}
		out.Members = l.Members()
		for _, m := range out.Members {
			names[m.ID] = m.Name
		}
		machines := map[string]string{}
		out.Machines = []machineView{}
		for _, m := range l.Machines() {
			machines[m.ID] = m.Name
			out.Machines = append(out.Machines, machineView{Equipment: m, Versions: l.Versions(m.ID)})
		}
		out.Bookings = []bookingView{}
		for _, b := range l.Bookings() {
			v := bookingView{BookingState: b, MemberName: names[b.Member], MachineName: machines[b.Equipment], Minutes: ssf.Minutes(b.Start, b.End), UsedBy: l.BookingUsedBy(b.ID)}
			switch {
			case b.Cancelled != nil:
				v.Status = "cancelled"
			case v.UsedBy != "":
				v.Status = "used"
			case b.End < nowClock:
				v.Status = "no-show"
			case b.Start <= nowClock:
				v.Status = "under way"
			default:
				v.Status = "upcoming"
			}
			out.Bookings = append(out.Bookings, v)
		}
		out.Sessions = []sessionView{}
		for _, st := range l.Sessions() {
			v := sessionView{SessionState: st, MachineName: machines[st.Current.Equipment], Minutes: ssf.Minutes(st.Current.Start, st.Current.End), Names: map[string]string{}, Paid: map[string]int64{}}
			for _, h := range st.History {
				for _, ln := range h.Lines {
					v.Names[ln.Member] = names[ln.Member]
				}
			}
			for _, ln := range st.Current.Lines {
				v.Paid[ln.Member] = l.Paid(st.Current.ID, ln.Member)
			}
			out.Sessions = append(out.Sessions, v)
		}
		out.Payments = l.Payments()
		out.Outstanding = l.Outstanding()
		out.LookAlikes = l.LookAlikes()
		out.Entries, out.HeadHash = l.Head()
		out.Broken = l.Broken
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) report(r *http.Request) (ssf.Report, error) {
	q := r.URL.Query()
	var rep ssf.Report
	var err error
	s.store.Read(func(l *ssf.Ledger) { rep, err = l.Report(q.Get("from"), q.Get("to"), s.now()) })
	return rep, err
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	rep, err := s.report(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleReportCSV(w http.ResponseWriter, r *http.Request) {
	rep, err := s.report(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="ssf-report-%s-to-%s.csv"`, rep.From, rep.To))
	// The status line goes out with the first byte, so a write that fails
	// part-way can only stop; the owner downloads it again.
	_ = rep.WriteCSV(w)
}

func (s *Server) handleFee(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var out ssf.FeeSuggestion
	var err error
	s.store.Read(func(l *ssf.Ledger) { out, err = l.SuggestFee(q.Get("equipment"), q.Get("start"), q.Get("end")) })
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type verifyResponse struct {
	OK       bool       `json:"ok"`
	Entries  int        `json:"entries"`
	HeadHash string     `json:"headHash"`
	Break    *ssf.Break `json:"break"`
}

func (s *Server) handleVerify(w http.ResponseWriter, _ *http.Request) {
	var out verifyResponse
	s.store.Read(func(l *ssf.Ledger) {
		out.Break = ssf.Verify(l.Entries)
		out.OK = out.Break == nil
		out.Entries, out.HeadHash = l.Head()
	})
	writeJSON(w, http.StatusOK, out)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
