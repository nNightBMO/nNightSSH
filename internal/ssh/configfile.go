package ssh

// configfile.go manages the nssh-owned block inside ~/.ssh/config:
// `nssh config init` writes it between stable markers, idempotently, so
// every inventory host is also reachable as `ssh nssh-<name>`.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Markers delimit the nssh-managed block in ~/.ssh/config.
const (
	ConfigMarkStart = "# >>> nssh >>>"
	ConfigMarkEnd   = "# <<< nssh <<<"
)

// SshConfigPath returns the ~/.ssh/config location.
func SshConfigPath() (string, error) {
	dir, err := SshDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config"), nil
}

// WriteConfigBlock replaces (or appends) the marked block in ~/.ssh/config.
// The file is read CRLF-safe and written atomically with mode 0600.
func WriteConfigBlock(block string) error {
	path, err := SshConfigPath()
	if err != nil {
		return err
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	kept := stripConfigBlock(string(existing))

	var b strings.Builder
	b.WriteString(strings.TrimRight(kept, "\n"))
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(ConfigMarkStart + "\n")
	b.WriteString(strings.TrimRight(block, "\n") + "\n")
	b.WriteString(ConfigMarkEnd + "\n")
	newData := b.String()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".nssh-tmp"
	if err := os.WriteFile(tmp, []byte(newData), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	return os.Rename(tmp, path)
}

// stripConfigBlock removes a previous nssh block (CRLF-safe) and returns
// the user-managed part of the config.
func stripConfigBlock(content string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var out []string
	inBlock := false
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		switch {
		case trimmed == ConfigMarkStart:
			inBlock = true
		case trimmed == ConfigMarkEnd:
			inBlock = false
		case !inBlock:
			out = append(out, ln)
		}
	}
	// Drop trailing blank lines; WriteConfigBlock re-adds separators.
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

// ConfigBlock builds the managed block body from rendered host stanzas.
func ConfigBlock(stanzas []string) string {
	return strings.Join(stanzas, "\n\n")
}
