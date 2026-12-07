package ssh

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// genKey creates an unencrypted ed25519 key pair at path.
func genKey(t *testing.T, path, passphrase string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	args := []string{"-q", "-t", "ed25519", "-f", path, "-N", passphrase, "-C", "test@nssh"}
	if out, err := exec.Command("ssh-keygen", args...).CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen unavailable: %v (%s)", err, out)
	}
}

// withHome points ~/.ssh at a fresh temporary directory.
func withHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows os.UserHomeDir
	return home
}

func TestKeyImportCopiesIntoSshDir(t *testing.T) {
	home := withHome(t)
	src := filepath.Join(home, "keys", "deploy_key")
	genKey(t, src, "")

	info, err := KeyImport(src, "", false)
	if err != nil {
		t.Fatalf("KeyImport: %v", err)
	}
	want := filepath.Join(home, ".ssh", "deploy_key")
	if info.Path != want {
		t.Fatalf("path = %s, want %s", info.Path, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("private key not copied: %v", err)
	}
	if _, err := os.Stat(want + ".pub"); err != nil {
		t.Fatalf(".pub not derived: %v", err)
	}
	if !strings.HasPrefix(info.Fingerprint, "SHA256:") {
		t.Fatalf("fingerprint = %q", info.Fingerprint)
	}
	if info.Type != "ED25519" {
		t.Fatalf("type = %q", info.Type)
	}
	// The inventory must show it now.
	keys, err := KeyList()
	if err != nil {
		t.Fatalf("KeyList: %v", err)
	}
	found := false
	for _, k := range keys {
		if k.Path == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("imported key missing from KeyList: %+v", keys)
	}
	// The source stays where it was (a copy, not a move).
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("source removed: %v", err)
	}
}

func TestKeyImportNameAndForce(t *testing.T) {
	home := withHome(t)
	src := filepath.Join(home, "id_old")
	genKey(t, src, "")

	if _, err := KeyImport(src, "custom_name", false); err != nil {
		t.Fatalf("named import: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh", "custom_name")); err != nil {
		t.Fatalf("named file missing: %v", err)
	}

	// Same destination again: refused without --force, fine with it.
	if _, err := KeyImport(src, "custom_name", false); err == nil {
		t.Fatal("a duplicate import must be refused")
	} else if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("error must be actionable, got %q", err)
	}
	if _, err := KeyImport(src, "custom_name", true); err != nil {
		t.Fatalf("forced import: %v", err)
	}

	// A path that escapes ~/.ssh is rejected.
	if _, err := KeyImport(src, "../evil", false); err == nil {
		t.Fatal("--name must not allow leaving ~/.ssh")
	}
}

func TestKeyImportRejectsBadInput(t *testing.T) {
	withHome(t)
	if _, err := KeyImport("", "", false); err == nil {
		t.Fatal("an empty path must be rejected")
	}
	if _, err := KeyImport("/nonexistent/key", "", false); err == nil {
		t.Fatal("a missing file must be rejected")
	} else if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error must say what is wrong, got %q", err)
	}
	if _, err := KeyImport(".", "", false); err == nil {
		t.Fatal("a directory must be rejected")
	}

	// Not a key at all.
	junk := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(junk, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := KeyImport(junk, "", false); err == nil {
		t.Fatal("a non-key file must be rejected")
	}
}

func TestKeyImportEncryptedKeyActionable(t *testing.T) {
	home := withHome(t)
	src := filepath.Join(home, "id_enc")
	genKey(t, src, "secretpass")

	_, err := KeyImport(src, "", false)
	if err == nil {
		t.Fatal("an encrypted key must be refused without a prompt")
	}
	if !strings.Contains(err.Error(), "encrypted") || !strings.Contains(err.Error(), "ssh-keygen -p") {
		t.Fatalf("error must explain how to unlock the key, got %q", err)
	}
	// Nothing may be written to ~/.ssh before the key is usable.
	if _, serr := os.Stat(filepath.Join(home, ".ssh", "id_enc")); serr == nil {
		t.Fatal("a refused import must not leave files behind")
	}
}

func TestFindExistingKeys(t *testing.T) {
	home := withHome(t)

	// A key already in ~/.ssh: listed, not "existing".
	genKey(t, filepath.Join(home, ".ssh", "id_ed25519"), "")
	// Keys outside ~/.ssh at different depths.
	genKey(t, filepath.Join(home, "work", "id_work"), "")
	genKey(t, filepath.Join(home, "a", "b", "c", "id_deep"), "")
	// Not a key.
	if err := os.WriteFile(filepath.Join(home, "readme.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}

	found, err := FindExistingKeys()
	if err != nil {
		t.Fatalf("FindExistingKeys: %v", err)
	}
	joined := strings.Join(found, "\n")
	if !strings.Contains(joined, filepath.Join("work", "id_work")) {
		t.Fatalf("missing work key: %v", found)
	}
	if strings.Contains(joined, filepath.Join(".ssh", "id_ed25519")) {
		t.Fatalf("already-listed key must be skipped: %v", found)
	}
	if strings.Contains(joined, "readme.txt") {
		t.Fatalf("non-key file must be skipped: %v", found)
	}
	// Depth bound: three levels below home is the limit (a/b/c/id_deep is
	// exactly at the boundary and must be found).
	if !strings.Contains(joined, "id_deep") {
		t.Fatalf("missing depth-3 key: %v", found)
	}
	// The result is sorted for a stable UI.
	for i := 1; i < len(found); i++ {
		if found[i-1] > found[i] {
			t.Fatalf("not sorted: %v", found)
		}
	}
}
