// Package snippet stores prepared commands (snippets.json): named remote
// commands you can replay on one or many hosts.
package snippet

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nssh/internal/config"
	"nssh/internal/fsutil"
)

// Version is the current schema version of snippets.json.
const Version = 1

// NameRe is the allowed character set for snippet names.
var NameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Path returns the full path of snippets.json.
func Path() string {
	return filepath.Join(config.Dir(), "snippets.json")
}

// Snippet is one prepared command.
type Snippet struct {
	Name        string   `json:"name"`
	Command     string   `json:"command"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// Store is the on-disk snippets.json document.
type Store struct {
	Version  int       `json:"version"`
	Snippets []Snippet `json:"snippets"`
}

// Load reads snippets.json; a missing file yields an empty store.
func Load() (*Store, error) {
	data, err := os.ReadFile(Path())
	if errors.Is(err, os.ErrNotExist) {
		return &Store{Version: Version, Snippets: []Snippet{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", Path(), err)
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", Path(), err)
	}
	if s.Version != Version {
		return nil, fmt.Errorf("unsupported snippets.json version %d (expected %d)", s.Version, Version)
	}
	if s.Snippets == nil {
		s.Snippets = []Snippet{}
	}
	return &s, nil
}

// Save writes snippets.json atomically after validation.
func (s *Store) Save() error {
	if err := s.Validate(); err != nil {
		return err
	}
	s.Version = Version
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode snippets: %w", err)
	}
	data = append(data, '\n')
	if err := fsutil.AtomicWrite(Path(), data); err != nil {
		return fmt.Errorf("save snippets: %w", err)
	}
	return nil
}

// Validate checks names, commands and duplicates.
func (s *Store) Validate() error {
	seen := map[string]bool{}
	for _, sn := range s.Snippets {
		if !NameRe.MatchString(sn.Name) {
			return fmt.Errorf("invalid snippet name %q — allowed characters: A-Z a-z 0-9 . _ -", sn.Name)
		}
		if strings.TrimSpace(sn.Command) == "" {
			return fmt.Errorf("snippet %q: command is empty", sn.Name)
		}
		if seen[sn.Name] {
			return fmt.Errorf("duplicate snippet name %q", sn.Name)
		}
		seen[sn.Name] = true
	}
	return nil
}

// Find returns the snippet with the given name, or nil.
func (s *Store) Find(name string) *Snippet {
	for i := range s.Snippets {
		if s.Snippets[i].Name == name {
			return &s.Snippets[i]
		}
	}
	return nil
}

// Upsert adds or replaces a snippet (matched by name) and persists.
// In-memory state is reverted when the save fails.
func (s *Store) Upsert(sn Snippet) error {
	sn.Name = strings.TrimSpace(sn.Name)
	sn.Command = strings.TrimSpace(sn.Command)
	if err := (&Store{Snippets: []Snippet{sn}}).Validate(); err != nil {
		return err
	}
	orig := append([]Snippet(nil), s.Snippets...)
	idx := -1
	for i := range s.Snippets {
		if s.Snippets[i].Name == sn.Name {
			idx = i
			break
		}
	}
	if idx >= 0 {
		s.Snippets[idx] = sn
	} else {
		s.Snippets = append(s.Snippets, sn)
	}
	if err := s.Save(); err != nil {
		s.Snippets = orig
		return err
	}
	return nil
}

// Remove deletes a snippet by name and persists the store.
func (s *Store) Remove(name string) error {
	orig := append([]Snippet(nil), s.Snippets...)
	idx := -1
	for i := range s.Snippets {
		if s.Snippets[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("snippet %q not found — run: nssh snippets list", name)
	}
	s.Snippets = append(s.Snippets[:idx], s.Snippets[idx+1:]...)
	if err := s.Save(); err != nil {
		s.Snippets = orig
		return err
	}
	return nil
}

// Search filters snippets by query (name, command, description, tags).
func (s *Store) Search(query string) []Snippet {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return append([]Snippet(nil), s.Snippets...)
	}
	var out []Snippet
	for _, sn := range s.Snippets {
		if strings.Contains(strings.ToLower(sn.Name), q) ||
			strings.Contains(strings.ToLower(sn.Command), q) ||
			strings.Contains(strings.ToLower(sn.Description), q) ||
			containsTagSubstr(sn, q) {
			out = append(out, sn)
		}
	}
	return out
}

func containsTagSubstr(sn Snippet, q string) bool {
	for _, t := range sn.Tags {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	return false
}
