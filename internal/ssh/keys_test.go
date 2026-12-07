package ssh

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseKeygenList(t *testing.T) {
	cases := []struct {
		in      string
		fp      string
		comment string
		ktype   string
		err     bool
	}{
		{
			in:      "256 SHA256:abc123 some comment (ED25519)\n",
			fp:      "SHA256:abc123",
			comment: "some comment",
			ktype:   "ED25519",
		},
		{
			in:      "3072 SHA256:xyz user@host (RSA)\n",
			fp:      "SHA256:xyz",
			comment: "user@host",
			ktype:   "RSA",
		},
		{
			in:      "256 SHA256:abc (ED25519)\n",
			fp:      "SHA256:abc",
			comment: "",
			ktype:   "ED25519",
		},
		{in: "", err: true},
		{in: "garbage", err: true},
		{in: "256 NOTAFINGERPRINT x (X)", err: true},
	}
	for _, tc := range cases {
		fp, comment, ktype, err := parseKeygenList(tc.in)
		if tc.err {
			if err == nil {
				t.Errorf("parseKeygenList(%q): expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseKeygenList(%q): %v", tc.in, err)
			continue
		}
		if fp != tc.fp || comment != tc.comment || ktype != tc.ktype {
			t.Errorf("got (%q,%q,%q), want (%q,%q,%q)",
				fp, comment, ktype, tc.fp, tc.comment, tc.ktype)
		}
	}
}

// Integration tests: they need ssh-keygen in PATH.

func requireKeygen(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not available")
	}
}

func TestKeyGenAndRemove(t *testing.T) {
	requireKeygen(t)
	path := filepath.Join(t.TempDir(), "id_ed25519_test")

	info, err := KeyGen(path, "ed25519", "test@nssh", false)
	if err != nil {
		t.Fatalf("KeyGen: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("private key missing: %v", err)
	}
	if _, err := os.Stat(path + ".pub"); err != nil {
		t.Errorf("public key missing: %v", err)
	}
	if !strings.HasPrefix(info.Fingerprint, "SHA256:") {
		t.Errorf("fingerprint = %q", info.Fingerprint)
	}
	if info.Comment != "test@nssh" || info.Type != "ED25519" {
		t.Errorf("info = %+v", info)
	}
	// Existing key without force must be refused (no silent overwrite).
	if _, err := KeyGen(path, "ed25519", "x", false); err == nil ||
		!strings.Contains(err.Error(), "--force") {
		t.Errorf("expected --force error, got %v", err)
	}
	// With force it succeeds.
	if _, err := KeyGen(path, "ed25519", "x", true); err != nil {
		t.Errorf("force regen: %v", err)
	}
	// Remove deletes both files.
	if err := KeyRemove(path); err != nil {
		t.Fatalf("KeyRemove: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("private key still present")
	}
	// Removing a missing key is an actionable error.
	if err := KeyRemove(path); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected not-found error, got %v", err)
	}
}

func TestKeyScanClosedPort(t *testing.T) {
	if _, err := exec.LookPath("ssh-keyscan"); err != nil {
		t.Skip("ssh-keyscan not available")
	}
	// Port 1 on localhost is closed: must be an error, never a panic.
	if _, err := KeyScan("127.0.0.1", 1); err == nil {
		t.Fatal("expected error scanning a closed port")
	}
}

func TestAgentStatusWithoutAgent(t *testing.T) {
	if _, err := exec.LookPath("ssh-add"); err != nil {
		t.Skip("ssh-add not available")
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	_, err := AgentStatus()
	// No agent → actionable error (exit code 2) OR, if a system agent is
	// wired differently, a list — both are valid; a panic is not.
	if err != nil && !strings.Contains(err.Error(), "ssh-agent") {
		t.Errorf("unexpected error: %v", err)
	}
}
