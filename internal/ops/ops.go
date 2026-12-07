// Package ops implements the long-running operations shared by CLI and TUI.
// Every operation reports progress exclusively through its emit callback:
// the CLI prints the lines, the TUI queues them on the log screen.
package ops

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"nssh/internal/config"
	"nssh/internal/fsutil"
	"nssh/internal/history"
	"nssh/internal/host"
	"nssh/internal/ssh"
	"nssh/internal/textutil"
)

// Spec is everything needed to open a connection to one host: either from
// the inventory or from a quick-connect target. Display fields (Hostname,
// User, Port) may be enriched from the effective ssh configuration.
// Identity (already ~-expanded) and Jump are carried explicitly because the
// Go SSH client used by the Sessions screen needs them too.
type Spec struct {
	Name     string // inventory alias ("" for quick connects)
	Hostname string // effective hostname (display)
	User     string // effective user (display)
	Port     int    // effective port (display)
	Identity string // identity file path (~ expanded), "" = default/agent
	Jump     string // ProxyJump inventory name, "" = direct
	Target   string // ssh destination argument
}

// Display renders the connection for log lines: "prod-web (deploy@10.0.0.5:22)".
func (s Spec) Display() string {
	addr := s.Hostname
	if s.User != "" {
		addr = s.User + "@" + addr
	}
	addr = fmt.Sprintf("%s:%d", addr, s.Port)
	if s.Name != "" && s.Name != s.Hostname {
		return fmt.Sprintf("%s (%s)", s.Name, addr)
	}
	return addr
}

// Resolve maps a connection request to a Spec: an inventory name wins,
// otherwise the string is parsed as quick-connect syntax. For quick targets
// the effective ~/.ssh/config values are resolved via `ssh -G` for display
// only — ssh applies its own config at connect time, so we pass just the
// options the user gave explicitly (-i/-p/-J). Inventory hosts pass all of
// their fields, since the inventory is the source of truth for them.
func Resolve(request string) (Spec, error) {
	request = strings.TrimSpace(request)
	if request == "" {
		return Spec{}, fmt.Errorf("empty target — expected <host> or user@host[:port]")
	}
	store, err := host.Load()
	if err != nil {
		return Spec{}, err
	}
	if h := store.Find(request); h != nil {
		spec := Spec{
			Name:     h.Name,
			Hostname: h.Hostname,
			User:     h.User,
			Port:     h.Port,
			Target:   sshTargetArg(h.User, h.Hostname),
		}
		if h.Identity != "" {
			spec.Identity = fsutil.ExpandHome(h.Identity)
		}
		spec.Jump = h.ProxyJump
		return spec, nil
	}

	t, err := ssh.ParseTarget(request)
	if err != nil {
		return Spec{}, err
	}
	spec := Spec{
		Hostname: t.Host,
		User:     t.User,
		Port:     t.Port,
		Target:   sshTargetArg(t.User, t.Host),
	}
	if spec.Port == 0 {
		spec.Port = 22
	}
	if t.Identity != "" {
		spec.Identity = fsutil.ExpandHome(t.Identity)
	}
	spec.Jump = t.Jump
	// Best effort: show the effective configuration for unknown aliases
	// (display only — never feed these values into the argument list).
	if ssh.Available() {
		if ec, e := ssh.Resolve(t.Host); e == nil {
			if ec.Hostname != "" {
				spec.Hostname = ec.Hostname
			}
			if spec.User == "" && ec.User != "" {
				spec.User = ec.User
			}
			if t.Port == 0 && ec.Port != "" {
				if p, e := strconv.Atoi(ec.Port); e == nil && p > 0 {
					spec.Port = p
				}
			}
		}
	}
	return spec, nil
}

func sshTargetArg(user, hostname string) string {
	if user != "" {
		return user + "@" + hostname
	}
	return hostname
}

// sshArgs builds the ssh argument list for a spec (the callers prepend
// the "ssh" tool name).
func sshArgs(spec Spec) []string {
	var args []string
	if spec.Identity != "" {
		args = append(args, "-i", spec.Identity)
	}
	if spec.Jump != "" {
		args = append(args, "-J", spec.Jump)
	}
	args = append(args, "-p", strconv.Itoa(spec.Port))
	return append(args, "--", spec.Target)
}

// Connect opens an interactive session with the process terminal attached
// and records it in the history journal.
func Connect(request string, emit func(string)) error {
	if err := ssh.Require(""); err != nil {
		return err
	}
	spec, err := Resolve(request)
	if err != nil {
		return err
	}
	emit("Resolving " + spec.Display())
	emit("Connecting as " + spec.Display())

	touchRecent(spec)

	start := time.Now()
	args := append([]string{"ssh"}, sshArgs(spec)...)
	err = ssh.RunInteractive(args...)
	status := statusOf(err, false)
	emit(fmt.Sprintf("--- %s, %s", status, textutil.Duration(time.Since(start))))
	_ = record(spec, history.KindShell, "", start, status)
	return err
}

// Exec runs one remote command with streaming output and records it.
func Exec(request, cmdline string, emit func(string)) error {
	if err := ssh.Require(""); err != nil {
		return err
	}
	if strings.TrimSpace(cmdline) == "" {
		return fmt.Errorf("empty command")
	}
	spec, err := Resolve(request)
	if err != nil {
		return err
	}
	emit(fmt.Sprintf("Running on %s: %s", spec.Display(), cmdline))

	start := time.Now()
	args := []string{"ssh", "-o", "StrictHostKeyChecking=accept-new"}
	args = append(args, sshArgs(spec)...)
	args = append(args, cmdline)
	err = ssh.ExecStream(emit, args...)
	// Output was already streamed line by line; give the final error a
	// compact summary instead of an empty "ssh ... failed".
	if ee, ok := err.(*ssh.ExecError); ok && strings.TrimSpace(ee.Stderr) == "" {
		ee.Stderr = fmt.Sprintf("remote command failed (exit %d)", ee.Code)
		err = ee
	}
	code := exitCode(err)
	status := statusOf(err, false)
	emit(fmt.Sprintf("--- exit %d, %s", code, textutil.Duration(time.Since(start))))
	_ = record(spec, history.KindExec, cmdline, start, status)
	return err
}

// Batch runs one command on several hosts sequentially; each host gets its
// own log section. The first failure does not stop the batch.
func Batch(requests []string, cmdline string, emit func(string)) (failed int) {
	for _, req := range requests {
		emit(fmt.Sprintf("=== %s ===", req))
		if err := Exec(req, cmdline, emit); err != nil {
			failed++
			emit(fmt.Sprintf("!!! %s failed: %v", req, err))
		}
	}
	return failed
}

// ShellCommand builds the interactive ssh command for the TUI: bubbletea
// suspends the UI via tea.ExecProcess, hands the terminal to ssh and
// restores the TUI afterwards. Pair it with RecordShell in the callback.
func ShellCommand(request string) (*exec.Cmd, Spec, error) {
	if err := ssh.Require(""); err != nil {
		return nil, Spec{}, err
	}
	spec, err := Resolve(request)
	if err != nil {
		return nil, Spec{}, err
	}
	args := append([]string{"ssh"}, sshArgs(spec)...)
	return exec.Command(args[0], args[1:]...), spec, nil
}

// RecordShell journals an interactive session that ran through
// ShellCommand (the TUI path; CLI sessions are journaled by Connect).
func RecordShell(spec Spec, start time.Time, runErr error) {
	_ = record(spec, history.KindShell, "", start, statusOf(runErr, false))
}

// Check probes a host (inventory name or quick target) for availability.
func Check(request string, timeout time.Duration) (bool, time.Duration, error) {
	if err := ssh.Require(""); err != nil {
		return false, 0, err
	}
	spec, err := Resolve(request)
	if err != nil {
		return false, 0, err
	}
	args := append([]string{"ssh"}, sshArgs(spec)...)
	return ssh.Check(timeout, args...)
}

func touchRecent(spec Spec) {
	if spec.Name == "" {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		return
	}
	cfg.TouchRecent(spec.Name, 10)
	_ = cfg.Save()
}

func record(spec Spec, kind, cmd string, start time.Time, status string) error {
	st, err := history.Load()
	if err != nil {
		return err
	}
	return st.Add(history.Entry{
		Host:       spec.Name,
		Target:     spec.Display(),
		Kind:       kind,
		Command:    cmd,
		StartedAt:  start,
		DurationMS: time.Since(start).Milliseconds(),
		Status:     status,
	})
}

// statusOf maps an operation result to a history status.
func statusOf(err error, interrupted bool) string {
	if interrupted {
		return history.StatusInterrupted
	}
	if err == nil {
		return history.StatusOK
	}
	if ee, ok := err.(*ssh.ExecError); ok && ee.Code == 255 {
		// 255 is ssh's own "connection failed" convention.
		return history.StatusError
	}
	return history.StatusError
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*ssh.ExecError); ok {
		return ee.Code
	}
	return -1
}

// IsTerminal reports whether stdout is an interactive terminal (used by
// callers deciding between streaming and passthrough modes).
func IsTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
