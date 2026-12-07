package history

import (
	"strings"
	"testing"
	"time"

	"nssh/internal/testutil"
)

func TestAddSearchClear(t *testing.T) {
	testutil.IsolateConfig(t)
	st, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 5; i++ {
		if err := st.Add(Entry{
			Host:      "h" + string(rune('a'+i)),
			Target:    "u@10.0.0.5:22",
			Kind:      KindShell,
			StartedAt: base.Add(time.Duration(i) * time.Minute),
			Status:    StatusOK,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Newest first.
	if st.Entries[0].Host != "he" || st.Entries[4].Host != "ha" {
		t.Fatalf("order wrong: first=%s last=%s", st.Entries[0].Host, st.Entries[4].Host)
	}
	// Reload from disk.
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 5 {
		t.Fatalf("got %d entries", len(reloaded.Entries))
	}
	// Search by command substring.
	if err := reloaded.Add(Entry{Kind: KindExec, Command: "systemctl status app", Target: "x:22", Status: StatusOK}); err != nil {
		t.Fatal(err)
	}
	got := reloaded.Search("systemctl", 0)
	if len(got) != 1 || got[0].Command != "systemctl status app" {
		t.Fatalf("search: %+v", got)
	}
	// Limit.
	if got := reloaded.Search("", 2); len(got) != 2 {
		t.Fatalf("limit: got %d", len(got))
	}
	// Clear.
	if err := reloaded.Clear(); err != nil {
		t.Fatal(err)
	}
	after, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Entries) != 0 {
		t.Fatalf("clear failed: %d entries", len(after.Entries))
	}
}

func TestMaxEntriesCap(t *testing.T) {
	testutil.IsolateConfig(t)
	st, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < MaxEntries+20; i++ {
		if err := st.Add(Entry{Target: "t", Kind: KindShell, Status: StatusOK}); err != nil {
			t.Fatal(err)
		}
	}
	if len(st.Entries) > MaxEntries {
		t.Fatalf("in-memory entries = %d, want <= %d", len(st.Entries), MaxEntries)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != MaxEntries {
		t.Fatalf("disk entries = %d, want %d", len(reloaded.Entries), MaxEntries)
	}
}

func TestAddFillsIDAndStatus(t *testing.T) {
	testutil.IsolateConfig(t)
	st, _ := Load()
	if err := st.Add(Entry{Target: "x:22", Kind: KindExec}); err != nil {
		t.Fatal(err)
	}
	e := st.Entries[0]
	if !strings.HasPrefix(e.ID, "h_") {
		t.Errorf("id = %q", e.ID)
	}
	if e.Status != StatusOK {
		t.Errorf("status = %q", e.Status)
	}
	if e.StartedAt.IsZero() {
		t.Error("StartedAt not filled")
	}
}

func TestUnknownVersionRejected(t *testing.T) {
	testutil.IsolateConfig(t)
	testutil.WriteFile(t, Path(), `{"version": 7, "entries": []}`)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "version 7") {
		t.Fatalf("expected version error, got %v", err)
	}
}
