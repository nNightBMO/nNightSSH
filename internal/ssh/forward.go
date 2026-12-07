package ssh

// forward.go implements background port tunnels: `ssh -N -L/-R/-D`
// multiplexed through a ControlMaster socket (unix) with a pid-file
// fallback everywhere, so `ssh -O exit` can stop them cleanly.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// ForwardSpec is one port-forward rule (mirrors host.Forward).
type ForwardSpec struct {
	Type   string // local | remote | dynamic
	Listen string // e.g. 127.0.0.1:5432
	Target string // e.g. localhost:5432 (unused for dynamic)
}

// Flag renders the ssh command-line flag for the forward, e.g.
// "-L127.0.0.1:5432:localhost:5432" or "-D127.0.0.1:1080".
func (f ForwardSpec) Flag() (string, error) {
	switch f.Type {
	case "local", "remote", "dynamic":
	default:
		return "", fmt.Errorf("forward type %q must be local, remote or dynamic", f.Type)
	}
	if strings.TrimSpace(f.Listen) == "" {
		return "", fmt.Errorf("forward listen address is empty")
	}
	flag := map[string]string{"local": "-L", "remote": "-R", "dynamic": "-D"}[f.Type]
	if f.Type == "dynamic" {
		return flag + f.Listen, nil
	}
	if strings.TrimSpace(f.Target) == "" {
		return "", fmt.Errorf("forward target %q needs a listen address and a target (listen:target)", f.Type)
	}
	return flag + f.Listen + ":" + f.Target, nil
}

// FwdState is the record of one running tunnel.
type FwdState struct {
	Host    string    `json:"host"` // label: inventory name or target
	Target  string    `json:"target"`
	Pid     int       `json:"pid"`
	Socket  string    `json:"socket,omitempty"`
	Started time.Time `json:"started"`
	Flags   []string  `json:"flags"`
}

// FwdDir is where tunnel state files live (inside the nssh config dir).
func FwdDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config directory: %w", err)
	}
	return filepath.Join(base, "nssh", "fwd"), nil
}

func fwdStatePath(label string) (string, error) {
	dir, err := FwdDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, sanitizeLabel(label)+".json"), nil
}

func sanitizeLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9', r == '.', r == '_', r == '-', r == '@':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "tunnel"
	}
	return b.String()
}

// StartForward launches `ssh -N` with the given forward + connection
// arguments in the background and records its state. It returns once the
// tunnel is established (ControlMaster socket appears) or fails fast with
// the ssh log tail as the actionable error.
func StartForward(label, destination string, args []string) (*FwdState, error) {
	if err := Require(""); err != nil {
		return nil, err
	}
	path, err := fwdStatePath(label)
	if err != nil {
		return nil, err
	}
	if old, err := LoadFwdState(path); err == nil && old.alive() {
		return nil, fmt.Errorf("tunnel for %s is already running (pid %d) — "+
			"stop it first: nssh fwd %s stop", label, old.Pid, label)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st := &FwdState{
		Host:    label,
		Target:  destination,
		Started: time.Now().UTC(),
		Flags:   forwardFlags(args),
	}

	sshArgs := []string{"-N", "-o", "ExitOnForwardFailure=yes"}
	if runtime.GOOS != "windows" {
		st.Socket = filepath.Join(dir, sanitizeLabel(label)+".sock")
		sshArgs = append(sshArgs, "-M", "-S", st.Socket)
	}
	sshArgs = append(sshArgs, args...)

	cmd := exec.Command("ssh", sshArgs...)
	logPath := filepath.Join(dir, sanitizeLabel(label)+".log")
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		defer logf.Close()
		fmt.Fprintf(logf, "\n=== %s start %s ===\n", time.Now().Format(time.RFC3339), strings.Join(sshArgs, " "))
		cmd.Stdout = logf
		cmd.Stderr = logf
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh: %w", err)
	}
	st.Pid = cmd.Process.Pid
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	// Readiness: the ControlMaster socket appears once the master session
	// is up; without it (windows) assume success after a short grace.
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case err := <-exited:
			return nil, fmt.Errorf("tunnel %s failed to start: %s%s",
				label, fwdLogTail(logPath), fwdExitHint(err))
		default:
		}
		if st.Socket != "" {
			if fi, serr := os.Stat(st.Socket); serr == nil && fi.Mode()&os.ModeSocket != 0 {
				break
			}
		} else if time.Since(st.Started) > 800*time.Millisecond {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			return nil, fmt.Errorf("tunnel %s did not come up within 10s: %s",
				label, fwdLogTail(logPath))
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := SaveFwdState(path, st); err != nil {
		// The tunnel is up; report the bookkeeping problem, don't kill it.
		return st, fmt.Errorf("tunnel started but state not saved: %w", err)
	}
	return st, nil
}

// StopForward stops a recorded tunnel: graceful `ssh -O exit` through the
// control socket when available, then a process kill as the fallback.
func StopForward(st *FwdState) error {
	if st == nil {
		return fmt.Errorf("no tunnel state")
	}
	stopped := false
	if st.Socket != "" && st.Target != "" {
		args := []string{"ssh", "-O", "exit", "-S", st.Socket, "--", st.Target}
		if _, err := run("", nil, args...); err == nil {
			stopped = true
		}
	}
	if st.Pid > 0 {
		if processAlive(st.Pid) {
			if p, err := os.FindProcess(st.Pid); err == nil {
				if runtime.GOOS == "windows" {
					if err := p.Kill(); err == nil {
						stopped = true
					}
				} else if err := p.Signal(syscall.SIGTERM); err == nil {
					stopped = true
				}
			}
		} else {
			stopped = true // already gone
		}
	}
	if !stopped {
		return fmt.Errorf("could not stop tunnel %s (pid %d) — kill it manually", st.Host, st.Pid)
	}
	return nil
}

// LoadFwdState reads one state file.
func LoadFwdState(path string) (*FwdState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var st FwdState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("read tunnel state %s: %w", path, err)
	}
	return &st, nil
}

// LoadFwdStateByLabel finds the recorded tunnel for a host label.
func LoadFwdStateByLabel(label string) (*FwdState, error) {
	path, err := fwdStatePath(label)
	if err != nil {
		return nil, err
	}
	return LoadFwdState(path)
}

// RemoveFwdState deletes the state file for a host label (after a stop).
func RemoveFwdState(label string) error {
	path, err := fwdStatePath(label)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// SaveFwdState writes one state file atomically.
func SaveFwdState(path string, st *FwdState) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ListFwdStates returns all recorded tunnels (alive or stale) sorted by
// host label; stale entries are marked with Pid <= 0 semantics via alive().
func ListFwdStates() ([]*FwdState, error) {
	dir, err := FwdDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*FwdState
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		st, err := LoadFwdState(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, st)
	}
	return out, nil
}

// Alive reports whether the tunnel process is still running.
func (st *FwdState) Alive() bool { return st.alive() }

func (st *FwdState) alive() bool {
	return st.Pid > 0 && processAlive(st.Pid)
}

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		// FindProcess opens a handle: an error means "no such process".
		return true
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// forwardFlags extracts the -L/-R/-D flags from an ssh argument list for
// display in the state file.
func forwardFlags(args []string) []string {
	var out []string
	for _, a := range args {
		if len(a) >= 2 && (a[0] == '-' &&
			(a[1] == 'L' || a[1] == 'R' || a[1] == 'D')) &&
			(len(a) == 2 || a[2] != '-') {
			out = append(out, a)
		}
	}
	return out
}

// fwdLogTail returns the last few non-empty lines of the ssh log so a
// failed start is actionable (bad key, refused connection, ...).
func fwdLogTail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return "see log: " + path
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var tail []string
	for i := len(lines) - 1; i >= 0 && len(tail) < 3; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" && !strings.HasPrefix(s, "===") {
			tail = append([]string{s}, tail...)
		}
	}
	if len(tail) == 0 {
		return "see log: " + path
	}
	return strings.Join(tail, "; ") + " (log: " + path + ")"
}

func fwdExitHint(err error) string {
	if err == nil {
		return ""
	}
	return "; " + err.Error()
}
