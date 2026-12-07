package snippet

import (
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

func TestLoadMissingYieldsEmpty(t *testing.T) {
	s := load(t)
	if len(s.Snippets) != 0 {
		t.Fatalf("expected empty store, got %d", len(s.Snippets))
	}
}

func TestUpsertFindRemove(t *testing.T) {
	s := load(t)
	if err := s.Upsert(Snippet{Name: "restart", Command: "systemctl restart app", Description: "Restart"}); err != nil {
		t.Fatal(err)
	}
	// Replace via upsert.
	if err := s.Upsert(Snippet{Name: "restart", Command: "systemctl restart worker"}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Snippets) != 1 || reloaded.Snippets[0].Command != "systemctl restart worker" {
		t.Fatalf("upsert: %+v", reloaded.Snippets)
	}
	if reloaded.Find("restart") == nil {
		t.Fatal("Find failed")
	}
	if err := reloaded.Remove("restart"); err != nil {
		t.Fatal(err)
	}
	after, _ := Load()
	if len(after.Snippets) != 0 {
		t.Fatal("remove not persisted")
	}
	if err := after.Remove("ghost"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected not-found, got %v", err)
	}
}

func TestValidation(t *testing.T) {
	s := load(t)
	if err := s.Upsert(Snippet{Name: "bad name", Command: "x"}); err == nil ||
		!strings.Contains(err.Error(), "invalid snippet name") {
		t.Errorf("expected name error, got %v", err)
	}
	if err := s.Upsert(Snippet{Name: "ok", Command: "   "}); err == nil ||
		!strings.Contains(err.Error(), "command is empty") {
		t.Errorf("expected empty-command error, got %v", err)
	}
	// Failed save must not leave the snippet in memory.
	if len(s.Snippets) != 0 {
		t.Fatalf("invalid snippet kept in memory: %+v", s.Snippets)
	}
}

func TestSearch(t *testing.T) {
	s := load(t)
	for _, sn := range []Snippet{
		{Name: "restart-app", Command: "systemctl restart app", Tags: []string{"ops"}},
		{Name: "disk-usage", Command: "df -h", Description: "disk space"},
		{Name: "tail-log", Command: "tail -f /var/log/app.log"},
	} {
		if err := s.Upsert(sn); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Search(""); len(got) != 3 {
		t.Errorf("empty query: %d", len(got))
	}
	if got := s.Search("systemctl"); len(got) != 1 || got[0].Name != "restart-app" {
		t.Errorf("by command: %+v", got)
	}
	if got := s.Search("DISK"); len(got) != 1 {
		t.Errorf("case-insensitive description: %+v", got)
	}
	if got := s.Search("ops"); len(got) != 1 {
		t.Errorf("by tag: %+v", got)
	}
	if got := s.Search("nothing"); len(got) != 0 {
		t.Errorf("expected no match: %+v", got)
	}
}

func TestUnknownVersionRejected(t *testing.T) {
	testutil.IsolateConfig(t)
	testutil.WriteFile(t, Path(), `{"version": 3, "snippets": []}`)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "version 3") {
		t.Fatalf("expected version error, got %v", err)
	}
}

func TestCRLFParses(t *testing.T) {
	testutil.IsolateConfig(t)
	testutil.WriteFile(t, Path(), "{\r\n  \"version\": 1,\r\n  \"snippets\": [\r\n    { \"name\": \"x\", \"command\": \"uptime\" }\r\n  ]\r\n}\r\n")
	s, err := Load()
	if err != nil {
		t.Fatalf("CRLF snippets.json: %v", err)
	}
	if len(s.Snippets) != 1 || s.Snippets[0].Command != "uptime" {
		t.Fatalf("content: %+v", s.Snippets)
	}
}
