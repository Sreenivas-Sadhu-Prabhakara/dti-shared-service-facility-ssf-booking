package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testServer(t *testing.T, path string) *Server {
	t.Helper()
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	s := NewServer(store, ui)
	clock := time.Date(2026, 12, 9, 17, 0, 0, 0, time.FixedZone("PHT", 8*3600))
	s.now = func() time.Time { return clock }
	return s
}

func call(t *testing.T, s *Server, method, path string, body any) (int, map[string]any, string) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:20690"+path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func TestRoundTripThroughTheAPIAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	s := testServer(t, path)
	steps := []struct {
		path string
		body any
	}{
		{"/api/equipment", map[string]any{"name": "Kiln 1", "hours": "8", "weekdays": []int{1, 2, 3, 4, 5}, "rate": "150", "from": "2026-12-01"}},
		{"/api/member", map[string]any{"name": "Sta. Ana Pottery"}},
		{"/api/booking", map[string]any{"equipment": "E-001", "member": "M-001", "start": "2026-12-09T08:00", "end": "2026-12-09T12:00"}},
		{"/api/session", map[string]any{"equipment": "E-001", "booking": "B-001", "operator": "Ana", "start": "2026-12-09T08:00", "end": "2026-12-09T11:30",
			"lines": []map[string]string{{"member": "M-001", "output": "40", "unit": "pcs", "fee": "525", "basis": "machine's hourly rate"}}}},
		{"/api/payment", map[string]any{"session": "S-001", "member": "M-001", "amount": "500", "receipt": "0001"}},
	}
	for _, st := range steps {
		if code, out, _ := call(t, s, "POST", st.path, st.body); code != 200 {
			t.Fatalf("%s: %d %v", st.path, code, out)
		}
	}
	// restart: a fresh store from the same file gives the same report
	s2 := testServer(t, path)
	code, rep, _ := call(t, s2, "GET", "/api/report?from=2026-12-07&to=2026-12-13", nil)
	if code != 200 {
		t.Fatalf("report %d %v", code, rep)
	}
	// 7–9 Dec: Mon, Tue, Wed = 24 h available; 3.5 h used = 14.6 %
	if rep["utilization"] != "14.6%" || rep["unique"].(float64) != 1 || rep["charged"].(float64) != 52500 || rep["collected"].(float64) != 50000 || rep["outstanding"].(float64) != 2500 {
		t.Fatalf("report after restart: %v", rep)
	}
	_, _, csv := call(t, s2, "GET", "/api/report.csv?from=2026-12-07&to=2026-12-13", nil)
	if !strings.Contains(csv, "not a DTI form") || !strings.Contains(csv, "14.6%") {
		t.Fatalf("csv:\n%s", csv)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("data file should be private: %v %v", info.Mode(), err)
	}
}

func TestLookAlikeAnswers409(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "l.json"))
	call(t, s, "POST", "/api/member", map[string]any{"name": "Liwayway Crafts"})
	code, out, _ := call(t, s, "POST", "/api/member", map[string]any{"name": "liwayway  crafts."})
	if code != http.StatusConflict || out["lookAlike"] == nil {
		t.Fatalf("%d %v", code, out)
	}
}

func TestForeignPagesAreRefused(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "l.json"))
	// a form post from another site: wrong content type
	req := httptest.NewRequest("POST", "http://127.0.0.1:20690/api/member", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain post: %d", rec.Code)
	}
	// a page on another origin
	req = httptest.NewRequest("POST", "http://127.0.0.1:20690/api/member", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin post: %d", rec.Code)
	}
	// a rebound domain name pointing at this address
	req = httptest.NewRequest("GET", "http://evil.example:20690/api/state", nil)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign host: %d", rec.Code)
	}
}

func TestDamagedFilesAreRefusedNotOpenedEmpty(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"empty":      "",
		"cut off":    `{"format":"dti-ssf-ledger/v1","entries":[{"v":"ssf-ledger-entry-v1","seq":1`,
		"foreign":    `{"format":"something-else","entries":[]}`,
		"no entries": `{"format":"dti-ssf-ledger/v1","entries":[]}`,
		"no list":    `{"format":"dti-ssf-ledger/v1"}`,
	}
	for name, content := range cases {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".json")
		_ = os.WriteFile(path, []byte(content), 0o600)
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s file opened as if it were fine", name)
		}
	}
}

func TestTamperedFileOpensReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.json")
	s := testServer(t, path)
	call(t, s, "POST", "/api/member", map[string]any{"name": "Sta. Ana Pottery"})
	call(t, s, "POST", "/api/member", map[string]any{"name": "Liwayway Crafts"})
	raw, _ := os.ReadFile(path)
	_ = os.WriteFile(path, bytes.Replace(raw, []byte("Liwayway"), []byte("Liwanag"), 1), 0o600)
	s2 := testServer(t, path)
	_, st, _ := call(t, s2, "GET", "/api/state", nil)
	if st["broken"] == nil {
		t.Fatal("the break must be reported in the state")
	}
	code, out, _ := call(t, s2, "POST", "/api/member", map[string]any{"name": "Third"})
	if code == 200 || !strings.Contains(out["error"].(string), "integrity check at entry 2") {
		t.Fatalf("a broken log must refuse writes: %d %v", code, out)
	}
	_, v, _ := call(t, s2, "GET", "/api/verify", nil)
	if v["ok"] != false {
		t.Fatalf("verify: %v", v)
	}
}

func TestRefusedWriteLeavesFileUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.json")
	s := testServer(t, path)
	call(t, s, "POST", "/api/member", map[string]any{"name": "Sta. Ana Pottery"})
	before, _ := os.ReadFile(path)
	code, _, _ := call(t, s, "POST", "/api/booking", map[string]any{"equipment": "E-404", "member": "M-001", "start": "2026-12-10T08:00", "end": "2026-12-10T09:00"})
	after, _ := os.ReadFile(path)
	if code == 200 || !bytes.Equal(before, after) {
		t.Fatalf("a refused booking changed the file (%d)", code)
	}
	code, _, _ = call(t, s, "POST", "/api/member", map[string]any{"name": "x", "bogus": 1})
	if code != 400 {
		t.Fatalf("unknown field accepted: %d", code)
	}
}

func TestUIServes(t *testing.T) {
	s := testServer(t, filepath.Join(t.TempDir(), "l.json"))
	code, _, body := call(t, s, "GET", "/", nil)
	if code != 200 || !strings.Contains(body, "Shared Service Facility") {
		t.Fatalf("%d", code)
	}
}
