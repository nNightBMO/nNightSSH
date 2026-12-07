package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReadLinesCRLF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "batch.txt")
	content := "line one\r\nline two\r\nline three\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadLines(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"line one", "line two", "line three"}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines %q, want %d", len(lines), lines, len(want))
	}
	for i, l := range lines {
		if strings.Contains(l, "\r") {
			t.Errorf("line %d still contains CR: %q", i, l)
		}
		if l != want[i] {
			t.Errorf("line %d = %q, want %q", i, l, want[i])
		}
	}
}

func TestAtomicWriteReplacesExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "file.json")
	if err := AtomicWrite(path, []byte(`{"v":1}`)); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := AtomicWrite(path, []byte(`{"v":2}`)); err != nil {
		t.Fatalf("second write: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"v":2}` {
		t.Fatalf("content = %q", data)
	}
	// No temp leftovers.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 file, got %d", len(entries))
	}
}

func TestAtomicWriteKeepsOldFileOnFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.json")
	if err := AtomicWrite(path, []byte("original")); err != nil {
		t.Fatal(err)
	}
	// Writing to a directory path fails after the old file exists.
	if err := AtomicWrite(filepath.Join(path, "nested"), []byte("x")); err == nil {
		t.Fatal("expected error writing into a file-as-directory")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "original" {
		t.Fatalf("old file corrupted: %q", data)
	}
}

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	if got := ExpandHome("~"); got != home {
		t.Errorf("~ = %q, want %q", got, home)
	}
	if got := ExpandHome("~/k"); got != filepath.Join(home, "k") {
		t.Errorf("~/k = %q", got)
	}
	if got := ExpandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("absolute path changed: %q", got)
	}
	if got := ExpandHome(""); got != "" {
		t.Errorf("empty path changed: %q", got)
	}
}

func TestIsRootNeverComparesToSlash(t *testing.T) {
	if runtime.GOOS == "windows" {
		if !IsRoot(`C:\`) {
			t.Error(`C:\ should be root`)
		}
		if IsRoot(`C:\dir`) {
			t.Error(`C:\dir should not be root`)
		}
		return
	}
	if !IsRoot("/") {
		t.Error("/ should be root")
	}
	if IsRoot("/var") {
		t.Error("/var should not be root")
	}
}

func TestSamePath(t *testing.T) {
	if SamePath("/a/b", "/a/c") {
		t.Error("different paths reported equal")
	}
	if !SamePath("/a/./b", "/a/b") {
		t.Error(" Clean() should normalize")
	}
	if runtime.GOOS == "windows" {
		if !SamePath(`C:\Dir\File`, `c:\dir\file`) {
			t.Error("windows paths should compare case-insensitively")
		}
	}
}
