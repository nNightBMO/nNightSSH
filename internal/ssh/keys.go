package ssh

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/ssh/agent"

	"nssh/internal/fsutil"
)

// KeyInfo describes one key pair found in ~/.ssh (or given explicitly).
type KeyInfo struct {
	Path        string // private key path ("" when only the .pub exists)
	PubPath     string
	Fingerprint string // SHA256:...
	Comment     string
	Type        string // ED25519, RSA, ...
	Loaded      bool   // present in the running ssh-agent
}

// AgentKey is a key loaded in the ssh-agent.
type AgentKey struct {
	Fingerprint string
	Comment     string
	Type        string
}

// SshDir returns ~/.ssh (created lazily by callers).
func SshDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("home directory: %w", err)
	}
	return filepath.Join(home, ".ssh"), nil
}

// KnownHostsPath returns the default known_hosts location.
func KnownHostsPath() (string, error) {
	dir, err := SshDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "known_hosts"), nil
}

// KeyList scans ~/.ssh for public keys and resolves fingerprints.
// A missing directory yields an empty list.
func KeyList() ([]KeyInfo, error) {
	dir, err := SshDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []KeyInfo{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var keys []KeyInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".pub") {
			continue
		}
		pub := filepath.Join(dir, e.Name())
		// Skip known_hosts.pub / authorized_keys.pub style files: a real
		// key pair has a private counterpart without the .pub suffix.
		priv := strings.TrimSuffix(pub, ".pub")
		if _, err := os.Stat(priv); err != nil {
			continue
		}
		info := KeyInfo{Path: priv, PubPath: pub}
		if fp, comment, ktype, err := PubKeyDetails(pub); err == nil {
			info.Fingerprint, info.Comment, info.Type = fp, comment, ktype
		}
		keys = append(keys, info)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Path < keys[j].Path })
	// Mark keys currently loaded in the agent.
	if loaded, err := AgentStatus(); err == nil {
		for i := range keys {
			for _, a := range loaded {
				if a.Fingerprint != "" && a.Fingerprint == keys[i].Fingerprint {
					keys[i].Loaded = true
					break
				}
			}
		}
	}
	return keys, nil
}

// PubKeyDetails runs `ssh-keygen -lf <pub>` and parses bits/fingerprint/
// comment/type from its output.
func PubKeyDetails(pubPath string) (fingerprint, comment, keyType string, err error) {
	out, err := run("", nil, "ssh-keygen", "-lf", pubPath)
	if err != nil {
		return "", "", "", err
	}
	return parseKeygenList(string(out))
}

// parseKeygenList parses "256 SHA256:abcd some comment (ED25519)".
func parseKeygenList(out string) (fingerprint, comment, keyType string, err error) {
	line := strings.TrimSpace(out)
	if line == "" {
		return "", "", "", errors.New("ssh-keygen returned no fingerprint")
	}
	if i := strings.Index(line, ": "); i >= 0 { // error style: "<file>: error"
		if !strings.Contains(line, "SHA256:") && strings.Contains(line, "error") {
			return "", "", "", errors.New(line)
		}
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return "", "", "", fmt.Errorf("unexpected ssh-keygen output: %q", line)
	}
	fingerprint = fields[1]
	if !strings.HasPrefix(fingerprint, "SHA256:") && !strings.HasPrefix(fingerprint, "MD5:") {
		return "", "", "", fmt.Errorf("unexpected fingerprint %q", fingerprint)
	}
	keyType = strings.TrimSuffix(fields[len(fields)-1], ")")
	keyType = strings.TrimPrefix(keyType, "(")
	if len(fields) > 3 {
		comment = strings.Join(fields[2:len(fields)-1], " ")
	}
	return fingerprint, comment, keyType, nil
}

// KeyGen creates a key pair at path. Existing files are only overwritten
// when force is set (otherwise ssh-keygen would prompt and hang).
func KeyGen(path, keyType, comment string, force bool) (KeyInfo, error) {
	if path == "" {
		return KeyInfo{}, errors.New("key path is empty")
	}
	if keyType == "" {
		keyType = "ed25519"
	}
	if comment == "" {
		host, _ := os.Hostname()
		user := os.Getenv("USER")
		if user == "" {
			user = os.Getenv("USERNAME")
		}
		comment = strings.TrimSpace(user + "@" + host)
	}
	for _, p := range []string{path, path + ".pub", path + ".old", path + ".pub.old"} {
		if _, err := os.Stat(p); err == nil {
			if !force {
				return KeyInfo{}, fmt.Errorf("key %s already exists — pass --force to overwrite", p)
			}
			if err := os.Remove(p); err != nil {
				return KeyInfo{}, fmt.Errorf("remove %s: %w", p, err)
			}
		}
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return KeyInfo{}, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	args := []string{"-q", "-t", keyType, "-f", path, "-N", "", "-C", comment}
	if keyType == "rsa" {
		args = append(args, "-b", "4096")
	}
	if _, err := run("", nil, append([]string{"ssh-keygen"}, args...)...); err != nil {
		return KeyInfo{}, err
	}
	info := KeyInfo{Path: path, PubPath: path + ".pub"}
	if fp, c, t, err := PubKeyDetails(info.PubPath); err == nil {
		info.Fingerprint, info.Comment, info.Type = fp, c, t
	}
	return info, nil
}

// KeyComment updates the comment of an existing key (ssh-keygen -c).
func KeyComment(path, comment string) error {
	if comment == "" {
		return errors.New("comment is empty")
	}
	return runErr("ssh-keygen", "-c", "-C", comment, "-f", path)
}

// KeyRemove deletes the private key, its .pub and stale .old backups.
func KeyRemove(path string) error {
	if path == "" {
		return errors.New("key path is empty")
	}
	removed := false
	for _, p := range []string{path, path + ".pub", path + ".old", path + ".pub.old"} {
		if err := os.Remove(p); err == nil {
			removed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", p, err)
		}
	}
	if !removed {
		return fmt.Errorf("key %s not found — run: nssh key list", path)
	}
	return nil
}

// AgentStatus lists keys in the running ssh-agent (ssh-add -l).
// Exit code 2 means no agent is running — reported as an actionable error.
func AgentStatus() ([]AgentKey, error) {
	out, code, err := runCode("", nil, "ssh-add", "-l")
	if err != nil {
		return nil, err
	}
	switch code {
	case 2:
		return nil, fmt.Errorf(
			"ssh-agent is not running — start it with: eval $(ssh-agent) (Linux/macOS) or set-service ssh-agent (Windows)")
	case 1:
		return []AgentKey{}, nil // agent up, no identities
	}
	var keys []AgentKey
	for _, line := range splitLines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		k := AgentKey{Fingerprint: fields[1]}
		if len(fields) > 2 {
			k.Comment = strings.Join(fields[2:], " ")
		}
		if i := strings.LastIndex(k.Comment, "("); i >= 0 && strings.HasSuffix(k.Comment, ")") {
			k.Type = strings.TrimSuffix(k.Comment[i:], ")")
			k.Comment = strings.TrimSpace(k.Comment[:i])
		}
		keys = append(keys, k)
	}
	return keys, nil
}

// AgentAdd loads a private key into the agent (ssh-add).
//
// An encrypted key needs its passphrase: ssh-add has no -P flag and would
// block on a prompt drawn on a terminal the TUI (or a batch run) does not
// own, so without a passphrase this returns ErrPassphraseRequired and the
// caller asks the user. With one the key is decrypted here and handed to
// the agent over its own protocol, so the secret never reaches a child
// process environment.
func AgentAdd(path, passphrase string) error {
	if err := Require("ssh-add"); err != nil {
		return err
	}
	if passphrase == "" {
		if KeyNeedsPassphrase(path) {
			return fmt.Errorf("%s is encrypted — %w", path, ErrPassphraseRequired)
		}
		if err := runErr("ssh-add", path); err != nil {
			return fmt.Errorf("%w — is ssh-agent running? start it with: eval $(ssh-agent)", err)
		}
		return nil
	}
	err := agentAddDirect(path, passphrase)
	var te *agentTransportError
	if errors.As(err, &te) {
		// No agent socket to talk to (the Windows agent lives behind a
		// named pipe): let ssh-add ask through this binary as SSH_ASKPASS.
		return agentAddAskpass(path, passphrase)
	}
	return err
}

// agentTransportError marks a failure to reach the agent at all; the
// caller may still fall back to the ssh-add binary.
type agentTransportError struct{ err error }

func (e *agentTransportError) Error() string { return e.err.Error() }
func (e *agentTransportError) Unwrap() error { return e.err }

// agentAddDirect decrypts the key locally and pushes it through the agent
// protocol over SSH_AUTH_SOCK. Key problems are returned as they are
// (ErrPassphraseRequired / ErrWrongPassphrase), unreachable agents are
// wrapped in agentTransportError.
func agentAddDirect(path, passphrase string) error {
	key, err := loadPrivateKey(path, passphrase)
	if err != nil {
		return err // a key problem: no point in trying ssh-add either
	}
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return &agentTransportError{err: errors.New("SSH_AUTH_SOCK is not set")}
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return &agentTransportError{err: err}
	}
	defer conn.Close()
	added := agent.AddedKey{PrivateKey: key, Comment: pubComment(path)}
	if err := agent.NewClient(conn).Add(added); err != nil {
		return fmt.Errorf("add %s to ssh-agent: %w", path, err)
	}
	return nil
}

// agentAddAskpass runs ssh-add with SSH_ASKPASS pointing back at this very
// binary: ssh-add then reads the passphrase from nssh (askpassEnv) instead
// of a terminal. Used where the agent socket cannot be dialled directly.
func agentAddAskpass(path, passphrase string) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("ssh-agent is unreachable (%w) and no askpass helper is available", err)
	}
	cmd := exec.Command("ssh-add", path)
	cmd.Env = append(os.Environ(),
		"SSH_ASKPASS="+self,
		"SSH_ASKPASS_REQUIRE=force",
		AskpassEnv+"="+passphrase,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s — is ssh-agent running? start it with: eval $(ssh-agent)", msg)
	}
	return nil
}

// AskpassEnv carries the passphrase for the hidden askpass helper mode of
// the nssh binary (see internal/cli). Kept here so both halves agree.
const AskpassEnv = "NSSH_ASKPASS_PASS"

// pubComment reads the comment of a key's .pub half ("" when absent).
func pubComment(path string) string {
	data, err := os.ReadFile(path + ".pub")
	if err != nil {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(string(data)))
	if len(fields) >= 3 {
		return strings.Join(fields[2:], " ")
	}
	return ""
}

// AgentRemove removes a key from the agent (ssh-add -d).
func AgentRemove(path string) error {
	if err := Require("ssh-add"); err != nil {
		return err
	}
	if err := runErr("ssh-add", "-d", path); err != nil {
		return fmt.Errorf("%w — is ssh-agent running? start it with: eval $(ssh-agent)", err)
	}
	return nil
}

// KeyScan fetches host keys (ssh-keyscan) and returns the raw lines.
func KeyScan(host string, port int) ([]string, error) {
	if err := Require("ssh-keyscan"); err != nil {
		return nil, err
	}
	if port <= 0 {
		port = 22
	}
	args := []string{"-T", "5", "-p", fmt.Sprint(port), "--", host}
	out, _, err := runCode("", nil, append([]string{"ssh-keyscan"}, args...)...)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, l := range splitLines(string(out)) {
		if strings.HasPrefix(l, "#") || strings.TrimSpace(l) == "" {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return nil, fmt.Errorf("no host keys returned for %s:%d — is the host up and sshd listening?", host, port)
	}
	return lines, nil
}

// HostKeyKnownLines returns all raw known_hosts lines stored for the host.
func HostKeyKnownLines(host string, port int) ([]string, error) {
	path, err := KnownHostsPath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	pattern := host
	if port > 0 && port != 22 {
		pattern = fmt.Sprintf("[%s]:%d", host, port)
	}
	out, code, err := runCode("", nil, "ssh-keygen", "-F", pattern, "-f", path)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, nil
	}
	var lines []string
	for _, l := range splitLines(string(out)) {
		if strings.HasPrefix(l, "|1|") {
			continue // hashed entry marker, not a key line
		}
		lines = append(lines, l)
	}
	return lines, nil
}

// HostKeyKnown reports whether known_hosts already stores a key for the
// host and returns the first matching raw line ("" when absent).
func HostKeyKnown(host string, port int) (bool, string, error) {
	lines, err := HostKeyKnownLines(host, port)
	if err != nil || len(lines) == 0 {
		return false, "", err
	}
	return true, lines[0], nil
}

// HostKeyChanged compares fresh keyscan lines against known_hosts entries
// for the same host: it reports a change only when the same key type is
// present on both sides with different fingerprints.
func HostKeyChanged(host string, port int, fresh []string) (changed bool, detail string, err error) {
	existing, err := HostKeyKnownLines(host, port)
	if err != nil || len(existing) == 0 {
		return false, "", err
	}
	oldByType := map[string]string{}
	for _, l := range existing {
		f := strings.Fields(l)
		if len(f) >= 2 {
			fp, e := FingerprintOfLine(l)
			if e == nil {
				oldByType[f[1]] = fp
			}
		}
	}
	for _, l := range fresh {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		oldFP, ok := oldByType[f[1]]
		if !ok {
			continue // new key type, not a change
		}
		newFP, e := FingerprintOfLine(l)
		if e != nil {
			continue
		}
		if newFP != oldFP {
			return true, fmt.Sprintf("%s: %s changed from %s to %s", host, f[1], oldFP, newFP), nil
		}
	}
	return false, "", nil
}

// KnownHostsAppend appends raw keyscan lines to ~/.ssh/known_hosts
// (creating the file 0600 and the directory 0700).
func KnownHostsAppend(lines []string) error {
	if len(lines) == 0 {
		return errors.New("no host key lines to append")
	}
	dir, err := SshDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	path := filepath.Join(dir, "known_hosts")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(strings.TrimRight(l, "\r\n"))
		b.WriteByte('\n')
	}
	if _, err := f.WriteString(b.String()); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return f.Sync()
}

// FingerprintOfLine fingerprints a single known_hosts-style line by
// writing it to a temp file and running ssh-keygen -lf on it.
func FingerprintOfLine(line string) (string, error) {
	tmp, err := os.CreateTemp("", "nssh-key-*")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.WriteString(strings.TrimRight(line, "\r\n") + "\n"); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	fp, _, _, err := PubKeyDetails(name)
	return fp, err
}

// runErr runs a tool and returns an error carrying its output.
func runErr(args ...string) error {
	_, err := run("", nil, args...)
	return err
}

// ExpandPath expands a leading "~" in key paths to the home directory.
func ExpandPath(p string) string {
	return fsutil.ExpandHome(p)
}

// KeyScanTimeout is the default ssh-keyscan timeout.
const KeyScanTimeout = 5 * time.Second
