// Package history stores the connection journal (history.json): every
// interactive connect and remote command execution appends an entry.
package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nssh/internal/config"
	"nssh/internal/fsutil"
)

// Version is the current schema version of history.json.
const Version = 1

// MaxEntries caps the journal; oldest entries are dropped on save.
const MaxEntries = 500

// Entry kinds.
const (
	KindShell = "shell"
	KindExec  = "exec"
	KindBatch = "batch"
	KindFwd   = "fwd"
	KindSCP   = "scp"
)

// Entry statuses.
const (
	StatusOK          = "ok"
	StatusError       = "error"
	StatusInterrupted = "interrupted"
)

// Path returns the full path of history.json.
func Path() string {
	return filepath.Join(config.Dir(), "history.json")
}

// Entry is a single journal record.
type Entry struct {
	ID         string    `json:"id"`
	Host       string    `json:"host,omitempty"`    // inventory name, "" for quick connects
	Target     string    `json:"target"`            // user@hostname:port
	Kind       string    `json:"kind"`              // shell | exec | batch | fwd | scp
	Command    string    `json:"command,omitempty"` // for exec/batch
	StartedAt  time.Time `json:"started_at"`
	DurationMS int64     `json:"duration_ms"`
	Status     string    `json:"status"` // ok | error | interrupted
}

// Store is the on-disk history.json document.
type Store struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Load reads history.json; a missing file yields an empty store.
func Load() (*Store, error) {
	data, err := os.ReadFile(Path())
	if errors.Is(err, os.ErrNotExist) {
		return &Store{Version: Version, Entries: []Entry{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", Path(), err)
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", Path(), err)
	}
	if s.Version != Version {
		return nil, fmt.Errorf("unsupported history.json version %d (expected %d)", s.Version, Version)
	}
	if s.Entries == nil {
		s.Entries = []Entry{}
	}
	return &s, nil
}

// Save writes history.json atomically, trimming to MaxEntries.
func (s *Store) Save() error {
	s.Version = Version
	if len(s.Entries) > MaxEntries {
		s.Entries = s.Entries[len(s.Entries)-MaxEntries:]
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode history: %w", err)
	}
	data = append(data, '\n')
	if err := fsutil.AtomicWrite(Path(), data); err != nil {
		return fmt.Errorf("save history: %w", err)
	}
	return nil
}

// Add prepends an entry (newest first) and persists the journal.
// The entry gets an ID and StartedAt when empty.
func (s *Store) Add(e Entry) error {
	if e.StartedAt.IsZero() {
		e.StartedAt = time.Now()
	}
	if e.ID == "" {
		e.ID = fmt.Sprintf("h_%x", e.StartedAt.UnixNano())
	}
	if e.Status == "" {
		e.Status = StatusOK
	}
	s.Entries = append([]Entry{e}, s.Entries...)
	return s.Save()
}

// Search returns journal entries newest first, filtered by a
// case-insensitive query over host/target/command (empty = all).
// limit <= 0 means no limit.
func (s *Store) Search(query string, limit int) []Entry {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Entry, 0, len(s.Entries))
	for _, e := range s.Entries {
		if q != "" &&
			!strings.Contains(strings.ToLower(e.Host), q) &&
			!strings.Contains(strings.ToLower(e.Target), q) &&
			!strings.Contains(strings.ToLower(e.Command), q) {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// Clear wipes the journal.
func (s *Store) Clear() error {
	s.Entries = []Entry{}
	return s.Save()
}
