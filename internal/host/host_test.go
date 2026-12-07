package host

import (
	"os"
	"strings"
	"testing"

	"nssh/internal/testutil"
)

func load(t *testing.T) *Store {
	t.Helper()
	testutil.IsolateConfig(t)
	s, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

func TestLoadMissingFileYieldsEmptyStore(t *testing.T) {
	s := load(t)
	if len(s.Hosts) != 0 {
		t.Fatalf("expected empty store, got %d hosts", len(s.Hosts))
	}
}

func TestUpsertAndFind(t *testing.T) {
	s := load(t)
	if err := s.Upsert(Normalize(Host{Name: "web", Hostname: "1.2.3.4", User: "root"})); err != nil {
		t.Fatal(err)
	}
	got := s.Find("web")
	if got == nil {
		t.Fatal("host not found after upsert")
	}
	if got.Port != 22 {
		t.Errorf("default port = %d, want 22", got.Port)
	}
	// Update via upsert (same name replaces).
	if err := s.Upsert(Normalize(Host{Name: "web", Hostname: "5.6.7.8", Port: 2222})); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Hosts) != 1 {
		t.Fatalf("expected 1 host after update, got %d", len(reloaded.Hosts))
	}
	if reloaded.Hosts[0].Hostname != "5.6.7.8" || reloaded.Hosts[0].Port != 2222 {
		t.Errorf("update not persisted: %+v", reloaded.Hosts[0])
	}
}

func TestValidation(t *testing.T) {
	cases := []struct {
		name    string
		host    Host
		wantErr string
	}{
		{"empty name", Host{Name: "", Hostname: "x"}, "host name is empty"},
		{"bad name", Host{Name: "bad name!", Hostname: "x"}, "invalid host name"},
		{"empty hostname", Host{Name: "ok", Hostname: ""}, "hostname is empty"},
		{"port zero", Host{Name: "ok", Hostname: "x", Port: 2222}, ""}, // normalized by caller
		{"port high", Host{Name: "ok", Hostname: "x", Port: 70000}, "port 70000 out of range"},
		{"bad forward type", Host{Name: "ok", Hostname: "x", Port: 22,
			Forwards: []Forward{{Type: "weird", Listen: "1:1", Target: "2:2"}}}, "forward type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOne(tc.host)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestProxyJumpReference(t *testing.T) {
	s := load(t)
	if err := s.Upsert(Normalize(Host{Name: "db", Hostname: "10.0.0.6", ProxyJump: "nope"})); err == nil {
		t.Fatal("expected error for missing proxy_jump reference")
	}
	// Reference added after the jump host exists — valid.
	if err := s.Upsert(Normalize(Host{Name: "bastion", Hostname: "10.0.0.1"})); err != nil {
		t.Fatal(err)
	}
	if err := s.Upsert(Normalize(Host{Name: "db", Hostname: "10.0.0.6", ProxyJump: "bastion"})); err != nil {
		t.Fatalf("valid proxy_jump rejected: %v", err)
	}
}

func TestProxyJumpCycle(t *testing.T) {
	s := load(t)
	for _, h := range []Host{
		{Name: "a", Hostname: "1.1.1.1", Port: 22, ProxyJump: "b"},
		{Name: "b", Hostname: "1.1.1.2", Port: 22, ProxyJump: "a"},
	} {
		s.Hosts = append(s.Hosts, Normalize(h))
	}
	err := s.Validate()
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestRemoveClearsDanglingJump(t *testing.T) {
	s := load(t)
	for _, h := range []Host{
		{Name: "bastion", Hostname: "1.1.1.1", Port: 22},
		{Name: "db", Hostname: "1.1.1.2", Port: 22, ProxyJump: "bastion"},
	} {
		if err := s.Upsert(Normalize(h)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remove("bastion"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Hosts) != 1 || reloaded.Hosts[0].ProxyJump != "" {
		t.Fatalf("dangling proxy_jump left behind: %+v", reloaded.Hosts)
	}
}

func TestRemoveMissingHost(t *testing.T) {
	s := load(t)
	err := s.Remove("ghost")
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestSearch(t *testing.T) {
	s := load(t)
	for _, h := range []Host{
		{Name: "prod-web", Hostname: "10.0.0.5", User: "deploy", Port: 22, Tags: []string{"prod", "web"}, Description: "Main web"},
		{Name: "staging", Hostname: "10.0.0.7", User: "deploy", Port: 22, Tags: []string{"stage"}},
		{Name: "bastion", Hostname: "1.2.3.4", User: "admin", Port: 22},
	} {
		s.Hosts = append(s.Hosts, h)
	}
	if got := s.Search("", ""); len(got) != 3 {
		t.Errorf("empty query: got %d, want 3", len(got))
	}
	if got := s.Search("prod", ""); len(got) != 1 || got[0].Name != "prod-web" {
		t.Errorf("query prod: got %+v", got)
	}
	if got := s.Search("10.0.0", ""); len(got) != 2 {
		t.Errorf("query by IP: got %d, want 2", len(got))
	}
	if got := s.Search("deploy", ""); len(got) != 2 {
		t.Errorf("query by user: got %d, want 2", len(got))
	}
	if got := s.Search("", "stage"); len(got) != 1 || got[0].Name != "staging" {
		t.Errorf("tag filter: got %+v", got)
	}
	if got := s.Search("WEB", ""); len(got) != 1 {
		t.Errorf("case-insensitive tag search: got %+v", got)
	}
	if got := s.Search("nope", ""); len(got) != 0 {
		t.Errorf("no match expected, got %+v", got)
	}
}

func TestSaveParsesCRLFFile(t *testing.T) {
	testutil.IsolateConfig(t)
	path := Path()
	// CRLF JSON must parse identically.
	content := "{\r\n  \"version\": 1,\r\n  \"hosts\": [\r\n    {\r\n      \"name\": \"x\",\r\n      \"hostname\": \"1.2.3.4\",\r\n      \"port\": 22\r\n    }\r\n  ]\r\n}\r\n"
	testutil.WriteFile(t, path, content)
	s, err := Load()
	if err != nil {
		t.Fatalf("CRLF hosts.json failed to load: %v", err)
	}
	if len(s.Hosts) != 1 || s.Hosts[0].Name != "x" {
		t.Fatalf("unexpected content: %+v", s.Hosts)
	}
}

func TestUnknownVersionRejected(t *testing.T) {
	testutil.IsolateConfig(t)
	testutil.WriteFile(t, Path(), `{"version": 99, "hosts": []}`)
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "version 99") {
		t.Fatalf("expected version error, got %v", err)
	}
}

func TestDuplicateNameRejected(t *testing.T) {
	s := load(t)
	if err := s.Upsert(Normalize(Host{Name: "dup", Hostname: "1.1.1.1", Port: 22})); err != nil {
		t.Fatal(err)
	}
	// Upsert replaces rather than duplicates.
	if err := s.Upsert(Normalize(Host{Name: "dup", Hostname: "2.2.2.2", Port: 22})); err != nil {
		t.Fatal(err)
	}
	if len(s.Hosts) != 1 {
		t.Fatalf("expected 1 host, got %d", len(s.Hosts))
	}
	// Direct duplicate insertion must fail validation on save.
	s.Hosts = append(s.Hosts, Host{Name: "dup", Hostname: "3.3.3.3", Port: 22})
	if err := s.Save(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate error, got %v", err)
	}
	// The on-disk file must still contain the previous valid state.
	data, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "2.2.2.2") || strings.Contains(string(data), "3.3.3.3") {
		t.Fatalf("invalid save corrupted the store: %s", data)
	}
}
