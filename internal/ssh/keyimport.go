package ssh

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"nssh/internal/fsutil"
)

// Walk bounds for FindExistingKeys: how many directory levels below the
// home directory are entered, and how big a file may be to be opened.
const (
	maxKeyScanDirDepth  = 3
	maxKeyScanFileSize  = 1 << 20 // 1 MiB — key pairs are tiny
	maxKeyScanFileParts = maxKeyScanDirDepth + 1
)

// KeyImport adds an existing key to ~/.ssh so that KeyList shows it: the
// private key is copied there when it lives elsewhere, and the .pub half
// is always derived from the private key (a key already sitting in ~/.ssh
// only gets its missing .pub).
//
// name selects the file name inside ~/.ssh (default: the source name),
// force replaces an existing destination.
func KeyImport(src, name string, force bool) (KeyInfo, error) {
	if err := Require("ssh-keygen"); err != nil {
		return KeyInfo{}, err
	}
	src = fsutil.ExpandHome(strings.TrimSpace(src))
	if src == "" {
		return KeyInfo{}, errors.New("key path is empty — pass the path of an existing private key")
	}
	st, err := os.Stat(src)
	if err != nil {
		return KeyInfo{}, fmt.Errorf("key %s not found — pass the path of an existing private key", src)
	}
	if st.IsDir() {
		return KeyInfo{}, fmt.Errorf("%s is a directory — pass the private key file", src)
	}
	sshDir, err := SshDir()
	if err != nil {
		return KeyInfo{}, err
	}
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		return KeyInfo{}, fmt.Errorf("create %s: %w", sshDir, err)
	}
	base := strings.TrimSpace(name)
	if base == "" {
		base = filepath.Base(src)
	}
	if base != filepath.Base(base) || base == "." || base == ".." || base == "" {
		return KeyInfo{}, fmt.Errorf("--name must be a file name inside ~/.ssh, got %q", name)
	}
	dest := filepath.Join(sshDir, base)

	// Derive the public half first: this validates the key and refuses an
	// encrypted one before anything is written to disk.
	pub, err := derivePublicKey(src)
	if err != nil {
		return KeyInfo{}, err
	}

	same := sameFile(src, dest)
	if !same {
		if _, err := os.Stat(dest); err == nil && !force {
			return KeyInfo{}, fmt.Errorf(
				"%s already exists — pass --force to replace it or --name <other> to keep both", dest)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return KeyInfo{}, fmt.Errorf("read %s: %w", src, err)
		}
		if err := fsutil.AtomicWrite(dest, data); err != nil {
			return KeyInfo{}, fmt.Errorf("import %s: %w", src, err)
		}
	}
	pubPath := dest + ".pub"
	if err := fsutil.AtomicWrite(pubPath, []byte(strings.TrimRight(pub, "\n")+"\n")); err != nil {
		return KeyInfo{}, fmt.Errorf("write %s: %w", pubPath, err)
	}
	// The public half is not a secret; AtomicWrite keeps 0600.
	_ = os.Chmod(pubPath, 0o644) // best effort — not significant on Windows

	info := KeyInfo{Path: dest, PubPath: pubPath}
	if fp, comment, ktype, err := PubKeyDetails(pubPath); err == nil {
		info.Fingerprint, info.Comment, info.Type = fp, comment, ktype
	}
	return info, nil
}

// derivePublicKey runs `ssh-keygen -y` on a private key. The empty -P is
// deliberate: it stops ssh-keygen from opening a passphrase prompt on the
// terminal, so an encrypted key fails immediately with a message the user
// can act on instead of hanging the CLI or the TUI.
func derivePublicKey(path string) (string, error) {
	out, err := run("", nil, "ssh-keygen", "-y", "-P", "", "-f", path)
	if err != nil {
		msg := err.Error()
		switch {
		case strings.Contains(msg, "passphrase"):
			return "", fmt.Errorf(
				"%s is encrypted — unlock it first: ssh-keygen -p -P <passphrase> -N '' -f %s", path, path)
		case strings.Contains(msg, "not a private key"):
			return "", fmt.Errorf("%s is not an SSH private key — pass the private key file", path)
		default:
			return "", fmt.Errorf("read the public key of %s: %w", path, err)
		}
	}
	pub := strings.TrimSpace(string(out))
	if pub == "" {
		return "", fmt.Errorf("ssh-keygen returned no public key for %s", path)
	}
	return pub, nil
}

// sameFile reports whether two paths point at the same file.
func sameFile(a, b string) bool {
	if fsutil.SamePath(a, b) {
		return true
	}
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// FindExistingKeys walks the home directory for private key files that
// KeyList does not show yet: keys living outside ~/.ssh and keys inside
// ~/.ssh that miss their .pub half. The walk is bounded (depth, size and
// noisy directories), so it stays fast even in a large home directory.
func FindExistingKeys() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("home directory: %w", err)
	}
	listed := map[string]bool{}
	if keys, err := KeyList(); err == nil {
		for _, k := range keys {
			listed[filepath.Clean(k.Path)] = true
		}
	}
	var found []string
	err = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entry: skip it, keep walking
		}
		rel, rerr := filepath.Rel(home, path)
		if rerr != nil {
			return nil
		}
		parts := 0
		if rel != "." {
			parts = strings.Count(rel, string(filepath.Separator)) + 1
		}
		if d.IsDir() {
			if path == home {
				return nil
			}
			if parts > maxKeyScanDirDepth {
				return filepath.SkipDir
			}
			if skipKeyScanDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if parts > maxKeyScanFileParts || !d.Type().IsRegular() {
			return nil
		}
		if listed[filepath.Clean(path)] {
			return nil // already visible in nssh key list
		}
		if looksLikePrivateKey(path) {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", home, err)
	}
	sort.Strings(found)
	return found, nil
}

// skipKeyScanDir names directories that never hold key pairs and are far
// too big to walk (hidden directories are skipped anyway, .ssh is the
// one exception).
func skipKeyScanDir(name string) bool {
	switch name {
	case "node_modules", "vendor", "Library", "go", "target", "build", "dist":
		return true
	}
	return false
}

// looksLikePrivateKey reports whether a file starts with a PEM/OpenSSH
// private key header. Only the first 512 bytes are read; the header must
// be at the very beginning so that random data merely containing the
// words "PRIVATE KEY" (caches, blobs) is not mistaken for a key.
func looksLikePrivateKey(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 || st.Size() > maxKeyScanFileSize {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, err := f.Read(buf)
	if err != nil || n == 0 {
		return false
	}
	head := strings.TrimLeft(string(buf[:n]), " \t\r\n\ufeff")
	return strings.HasPrefix(head, "-----BEGIN") && strings.Contains(head, "PRIVATE KEY-----")
}
