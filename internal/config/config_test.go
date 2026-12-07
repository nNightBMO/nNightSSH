package config

import (
	"strings"
	"testing"

	"nssh/internal/testutil"
)

func TestLoadMissingReturnsDefault(t *testing.T) {
	testutil.IsolateConfig(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != Version || c.Defaults.Port != 22 {
		t.Fatalf("unexpected default: %+v", c)
	}
}

func TestSaveLoadRoundtrip(t *testing.T) {
	testutil.IsolateConfig(t)
	c := Default()
	c.Defaults.User = "deploy"
	c.Defaults.Identity = "~/.ssh/id_ed25519"
	c.TouchRecent("alpha", 10)
	c.TouchRecent("beta", 10)
	c.TouchRecent("alpha", 10)
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got.Defaults.User != "deploy" || got.LastHost != "alpha" {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	if len(got.Recent) != 2 || got.Recent[0] != "alpha" || got.Recent[1] != "beta" {
		t.Fatalf("recent = %v", got.Recent)
	}
}

func TestTouchRecentCapsAtMax(t *testing.T) {
	c := Default()
	for _, h := range []string{"a", "b", "c", "d", "e"} {
		c.TouchRecent(h, 3)
	}
	if len(c.Recent) != 3 {
		t.Fatalf("len(recent) = %d, want 3", len(c.Recent))
	}
	if c.Recent[0] != "e" || c.Recent[2] != "c" {
		t.Fatalf("order wrong: %v", c.Recent)
	}
}

func TestUnknownVersionRejected(t *testing.T) {
	testutil.IsolateConfig(t)
	testutil.WriteFile(t, Path(), `{"version": 42}`)
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "version 42") {
		t.Fatalf("expected version error, got %v", err)
	}
}

func TestCRLFConfigParses(t *testing.T) {
	testutil.IsolateConfig(t)
	testutil.WriteFile(t, Path(), "{\r\n  \"version\": 1,\r\n  \"defaults\": { \"user\": \"root\", \"port\": 22 },\r\n  \"recent\": []\r\n}\r\n")
	c, err := Load()
	if err != nil {
		t.Fatalf("CRLF config failed: %v", err)
	}
	if c.Defaults.User != "root" {
		t.Fatalf("user = %q", c.Defaults.User)
	}
}
