package session

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func writeKey(t *testing.T, block *pem.Block) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "id_test")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestKeyNeedsPassphrase(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	enc, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if !KeyNeedsPassphrase(writeKey(t, enc)) {
		t.Fatal("encrypted key not detected")
	}

	plain, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	if KeyNeedsPassphrase(writeKey(t, plain)) {
		t.Fatal("plain key reported as encrypted")
	}

	if KeyNeedsPassphrase(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("missing key reported as encrypted")
	}
}

func TestKeyAuthPassphrase(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	path := writeKey(t, enc)

	if _, err := keyAuth(path, ""); err == nil {
		t.Fatal("want error without passphrase")
	} else if got := err.Error(); got == "" {
		t.Fatal("empty error")
	}
	if _, err := keyAuth(path, "wrong"); err == nil {
		t.Fatal("want error for wrong passphrase")
	}
	if m, err := keyAuth(path, "secret"); err != nil || m == nil {
		t.Fatalf("right passphrase failed: %v", err)
	}
}
