// Package testutil isolates configuration-dependent tests from the real
// user profile by redirecting every platform config location to a temp dir.
package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

// IsolateConfig points os.UserConfigDir/os.UserHomeDir at a fresh temp
// directory for the duration of the test and returns it.
func IsolateConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// os.UserConfigDir: XDG_CONFIG_HOME (linux), HOME (darwin), APPDATA (windows).
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("APPDATA", filepath.Join(dir, "AppData"))
	t.Setenv("HOME", filepath.Join(dir, "Home"))
	t.Setenv("USERPROFILE", filepath.Join(dir, "Home"))
	return dir
}

// WriteFile creates a file with parent dirs and returns its path.
func WriteFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}
