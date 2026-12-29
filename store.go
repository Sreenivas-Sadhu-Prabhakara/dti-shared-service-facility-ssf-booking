package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/dti-shared-service-facility-ssf-booking/internal/ssf"
)

// fileFormat names what the data file is, so a different JSON file pointed
// at by mistake is refused instead of being read as an empty ledger.
const fileFormat = "dti-ssf-ledger/v1"

type dataFile struct {
	Format  string      `json:"format"`
	Entries []ssf.Entry `json:"entries"`
}

// Store keeps the log in memory and on disk in one plain JSON file. Every
// write replays the log into a fresh ledger, applies the change, saves the file
// atomically, and only then replaces what is in memory, so a refused change
// or a failed save leaves memory and disk as they were.
type Store struct {
	mu     sync.RWMutex
	path   string
	ledger *ssf.Ledger
}

// OpenStore loads the data file, or starts an empty ledger if there is none
// yet. An empty, cut-off, foreign or unreplayable file is refused with what
// to do about it; a file whose hash chain is broken opens read-only, with the
// break named everywhere.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, ledger: ssf.New()}
	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or delete the file to start a new ledger", absolute)
	}
	var file dataFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON (it may have been cut off): %w; put your backup copy in its place", absolute, err)
	}
	if file.Format != fileFormat {
		return nil, fmt.Errorf("the data file %s is not a Shared Service Facility ledger file (format %q); point -data at the right file", absolute, file.Format)
	}
	// The tool never saves a ledger with no entries, so an empty list means the file was emptied by hand.
	if len(file.Entries) == 0 {
		return nil, fmt.Errorf("the data file %s holds no entries, which this tool never saves; put your backup copy in its place, or delete the file to start a new ledger", absolute)
	}
	d, err := ssf.Replay(file.Entries)
	if err != nil {
		return nil, fmt.Errorf("the data file %s is damaged: %w; put your backup copy in its place", absolute, err)
	}
	s.ledger = d
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn against the ledger under a read lock. fn must not change it.
func (s *Store) Read(fn func(d *ssf.Ledger)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.ledger)
}

// Write runs fn against a fresh replay of the log, saves the result, and only
// then makes it current.
func (s *Store) Write(fn func(d *ssf.Ledger) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := ssf.Replay(append([]ssf.Entry{}, s.ledger.Entries...))
	if err != nil {
		return err
	}
	if err := fn(next); err != nil {
		return err
	}
	if len(next.Entries) == len(s.ledger.Entries) {
		return nil
	}
	if err := s.save(next.Entries); err != nil {
		return err
	}
	s.ledger = next
	return nil
}

// save writes the data file atomically: a temporary file in the same
// directory, flushed, then renamed over the target.
func (s *Store) save(entries []ssf.Entry) error {
	raw, err := json.MarshalIndent(dataFile{Format: fileFormat, Entries: entries}, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the log: %w", err)
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// The log holds members' names, phone numbers and what they paid. It is readable by its owner's account and nobody else.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}
