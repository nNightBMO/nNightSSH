package ssh

import (
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	xssh "golang.org/x/crypto/ssh"
)

// ErrPassphraseRequired is wrapped by every error that means "this private
// key is encrypted and no passphrase was given". The CLI prompts on the
// terminal and the TUI opens its passphrase field, then the operation is
// retried with the passphrase.
var ErrPassphraseRequired = errors.New("passphrase required")

// ErrWrongPassphrase means the supplied passphrase does not unlock the
// key; callers that already asked once prompt again.
var ErrWrongPassphrase = errors.New("wrong passphrase")

// loadPrivateKey reads a private key and parses it, decrypting it with the
// supplied passphrase ("" = the key must be unencrypted). The key is parsed
// in-process instead of through `ssh-keygen -y -P` so that "no passphrase
// given" and "wrong passphrase" are distinguishable — and so that no tool
// can open a hidden prompt of its own.
func loadPrivateKey(path, passphrase string) (interface{}, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if passphrase == "" {
		key, err := xssh.ParseRawPrivateKey(data)
		if err == nil {
			return key, nil
		}
		var pe *xssh.PassphraseMissingError
		if errors.As(err, &pe) {
			return nil, fmt.Errorf("%s is encrypted — %w", path, ErrPassphraseRequired)
		}
		return nil, fmt.Errorf("%s is not an SSH private key — pass the private key file", path)
	}
	key, err := xssh.ParseRawPrivateKeyWithPassphrase(data, []byte(passphrase))
	if err == nil {
		return key, nil
	}
	if isWrongPassphrase(err) {
		return nil, fmt.Errorf("wrong passphrase for %s — %w", path, ErrWrongPassphrase)
	}
	// An unencrypted key simply ignores a supplied passphrase.
	if key, err := xssh.ParseRawPrivateKey(data); err == nil {
		return key, nil
	}
	return nil, fmt.Errorf("%s is not an SSH private key — pass the private key file", path)
}

// isWrongPassphrase recognises the decryption failures of x/crypto/ssh and
// crypto/x509 (OpenSSH, PEM and PKCS#8 keys report slightly differently).
func isWrongPassphrase(err error) bool {
	if errors.Is(err, x509.IncorrectPasswordError) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "password incorrect") ||
		strings.Contains(msg, "incorrect passphrase") ||
		strings.Contains(msg, "passphrase is incorrect")
}

// CheckPassphrase reports whether passphrase unlocks the private key at
// path: nil when it does, ErrPassphraseRequired when the key is encrypted
// and no passphrase was given, ErrWrongPassphrase when it does not fit.
func CheckPassphrase(path, passphrase string) error {
	_, err := loadPrivateKey(ExpandPath(path), passphrase)
	return err
}

// KeyNeedsPassphrase reports whether the private key file at path is
// encrypted (a missing or unreadable file is not).
func KeyNeedsPassphrase(path string) bool {
	_, err := loadPrivateKey(ExpandPath(path), "")
	return errors.Is(err, ErrPassphraseRequired)
}

// derivePublicKey returns the public half of a private key as an
// "ssh-ed25519 AAAA…" line (without comment), or an actionable error —
// ErrPassphraseRequired / ErrWrongPassphrase for encrypted keys.
func derivePublicKey(path, passphrase string) (string, error) {
	key, err := loadPrivateKey(path, passphrase)
	if err != nil {
		return "", err
	}
	signer, err := xssh.NewSignerFromKey(key)
	if err != nil {
		return "", fmt.Errorf("use the public key of %s: %w", path, err)
	}
	pub := strings.TrimSpace(string(xssh.MarshalAuthorizedKey(signer.PublicKey())))
	if pub == "" {
		return "", fmt.Errorf("no public key derived from %s", path)
	}
	return pub, nil
}
