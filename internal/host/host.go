// Package host stores the SSH host inventory (hosts.json).
package host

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

// Version is the current schema version of hosts.json.
const Version = 1

// NameRe is the allowed character set for host names (alias-like).
var NameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Path returns the full path of hosts.json.
func Path() string {
	return filepath.Join(config.Dir(), "hosts.json")
}

// Forward is a port-forwarding rule attached to a host.
type Forward struct {
	Type   string `json:"type"`   // local | remote | dynamic
	Listen string `json:"listen"` // e.g. 127.0.0.1:5432
	Target string `json:"target"` // e.g. localhost:5432 (not used for dynamic)
}

// Host is a stored SSH connection.
type Host struct {
	Name         string    `json:"name"`
	Hostname     string    `json:"hostname"`
	User         string    `json:"user,omitempty"`
	Port         int       `json:"port,omitempty"`
	Identity     string    `json:"identity,omitempty"`
	ProxyJump    string    `json:"proxy_jump,omitempty"`
	Tags         []string  `json:"tags,omitempty"`
	Description  string    `json:"description,omitempty"`
	Forwards     []Forward `json:"forwards,omitempty"`
	OnConnect    []string  `json:"on_connect,omitempty"`
	KnownHostsFP string    `json:"known_hosts_fp,omitempty"`
}

// Address renders user@hostname:port for display.
func (h Host) Address() string {
	addr := h.Hostname
	if h.User != "" {
		addr = h.User + "@" + addr
	}
	return fmt.Sprintf("%s:%d", addr, h.Port)
}

// Store is the on-disk hosts.json document.
type Store struct {
	Version int    `json:"version"`
	Hosts   []Host `json:"hosts"`
}

// Load reads hosts.json. A missing file yields an empty store.
func Load() (*Store, error) {
	data, err := os.ReadFile(Path())
	if errors.Is(err, os.ErrNotExist) {
		return &Store{Version: Version, Hosts: []Host{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", Path(), err)
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", Path(), err)
	}
	if s.Version != Version {
		return nil, fmt.Errorf(
			"unsupported hosts.json version %d (expected %d) — the file may come from a newer nssh",
			s.Version, Version)
	}
	if s.Hosts == nil {
		s.Hosts = []Host{}
	}
	return &s, nil
}

// Save writes hosts.json atomically after validation.
func (s *Store) Save() error {
	if err := s.Validate(); err != nil {
		return err
	}
	s.Version = Version
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode hosts: %w", err)
	}
	data = append(data, '\n')
	if err := fsutil.AtomicWrite(Path(), data); err != nil {
		return fmt.Errorf("save hosts: %w", err)
	}
	return nil
}

// Find returns the host with the given name, or nil.
func (s *Store) Find(name string) *Host {
	for i := range s.Hosts {
		if s.Hosts[i].Name == name {
			return &s.Hosts[i]
		}
	}
	return nil
}

// Upsert adds or replaces a host (matched by name) and persists the store.
// On a validation/save failure the in-memory state is reverted, so a failed
// write never leaves a broken host behind.
func (s *Store) Upsert(h Host) error {
	h = Normalize(h)
	if err := validateOne(h); err != nil {
		return err
	}
	orig := append([]Host(nil), s.Hosts...)
	idx := -1
	for i := range s.Hosts {
		if s.Hosts[i].Name == h.Name {
			idx = i
			break
		}
	}
	if idx >= 0 {
		s.Hosts[idx] = h
	} else {
		s.Hosts = append(s.Hosts, h)
	}
	if err := s.Save(); err != nil {
		s.Hosts = orig
		return err
	}
	return nil
}

// Remove deletes a host by name and persists the store. Dangling
// proxy_jump references are cleared. On failure the state is reverted.
func (s *Store) Remove(name string) error {
	orig := append([]Host(nil), s.Hosts...)
	idx := -1
	for i := range s.Hosts {
		if s.Hosts[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("host %q not found — run: nssh list", name)
	}
	s.Hosts = append(s.Hosts[:idx], s.Hosts[idx+1:]...)
	for i := range s.Hosts {
		if s.Hosts[i].ProxyJump == name {
			s.Hosts[i].ProxyJump = ""
		}
	}
	if err := s.Save(); err != nil {
		s.Hosts = orig
		return err
	}
	return nil
}

// Normalize applies defaults: port 22, trimmed fields, lower-cased name.
func Normalize(h Host) Host {
	h.Name = strings.TrimSpace(h.Name)
	h.Hostname = strings.TrimSpace(h.Hostname)
	h.User = strings.TrimSpace(h.User)
	h.Identity = strings.TrimSpace(h.Identity)
	h.ProxyJump = strings.TrimSpace(h.ProxyJump)
	if h.Port == 0 {
		h.Port = 22
	}
	return h
}

// Validate checks the whole store: names, ports, duplicate names,
// proxy_jump references and jump cycles.
func (s *Store) Validate() error {
	seen := make(map[string]bool, len(s.Hosts))
	for _, h := range s.Hosts {
		if err := validateOne(h); err != nil {
			return err
		}
		if seen[h.Name] {
			return fmt.Errorf("duplicate host name %q", h.Name)
		}
		seen[h.Name] = true
	}
	// proxy_jump references and cycles.
	for _, h := range s.Hosts {
		if h.ProxyJump == "" {
			continue
		}
		if !seen[h.ProxyJump] {
			return fmt.Errorf("host %q: proxy_jump %q not found in inventory — add it first or clear the field",
				h.Name, h.ProxyJump)
		}
	}
	for _, h := range s.Hosts {
		visited := map[string]bool{}
		cur := h.Name
		for cur != "" {
			if visited[cur] {
				return fmt.Errorf("host %q: proxy_jump chain forms a cycle", h.Name)
			}
			visited[cur] = true
			jp := s.Find(cur)
			if jp == nil {
				break
			}
			cur = jp.ProxyJump
		}
	}
	return nil
}

func validateOne(h Host) error {
	if h.Name == "" {
		return fmt.Errorf("host name is empty")
	}
	if !NameRe.MatchString(h.Name) {
		return fmt.Errorf("invalid host name %q — allowed characters: A-Z a-z 0-9 . _ -", h.Name)
	}
	if h.Hostname == "" {
		return fmt.Errorf("host %q: hostname is empty", h.Name)
	}
	if h.Port < 1 || h.Port > 65535 {
		return fmt.Errorf("host %q: port %d out of range 1-65535", h.Name, h.Port)
	}
	for _, f := range h.Forwards {
		switch f.Type {
		case "local", "remote", "dynamic":
		default:
			return fmt.Errorf("host %q: forward type %q must be local, remote or dynamic", h.Name, f.Type)
		}
		if f.Listen == "" {
			return fmt.Errorf("host %q: forward listen address is empty", h.Name)
		}
		if f.Type != "dynamic" && f.Target == "" {
			return fmt.Errorf("host %q: forward target is empty", h.Name)
		}
	}
	return nil
}

// AutoName derives a valid host alias from a hostname or address:
// lowercased, with characters outside [a-z0-9._-] replaced by "-".
func AutoName(hostname string) string {
	s := hostname
	if i := strings.IndexAny(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.Index(s, ":"); i >= 0 && !strings.Contains(s[i:], "]") {
		s = s[:i]
	}
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		out = "host"
	}
	return out
}

// Search filters hosts by free-text query (name, hostname, user, tags,
// description) and/or an exact tag. Query is case-insensitive; an empty
// query matches everything. Results keep inventory order.
func (s *Store) Search(query, tag string) []Host {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Host, 0, len(s.Hosts))
	for _, h := range s.Hosts {
		if tag != "" && !hasTag(h, tag) {
			continue
		}
		if q == "" {
			out = append(out, h)
			continue
		}
		if strings.Contains(strings.ToLower(h.Name), q) ||
			strings.Contains(strings.ToLower(h.Hostname), q) ||
			strings.Contains(strings.ToLower(h.User), q) ||
			strings.Contains(strings.ToLower(h.Description), q) ||
			hasTagSubstr(h, q) {
			out = append(out, h)
		}
	}
	return out
}

func hasTag(h Host, tag string) bool {
	for _, t := range h.Tags {
		if strings.EqualFold(t, tag) {
			return true
		}
	}
	return false
}

func hasTagSubstr(h Host, q string) bool {
	for _, t := range h.Tags {
		if strings.Contains(strings.ToLower(t), q) {
			return true
		}
	}
	return false
}
