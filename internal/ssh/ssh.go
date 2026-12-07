// Package ssh wraps the system OpenSSH command-line tools. nssh never
// implements the SSH protocol itself; every operation shells out to
// ssh/scp/sftp/ssh-keygen/ssh-add/ssh-keyscan and streams its output.
package ssh

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Available reports whether an ssh binary is present in PATH.
func Available() bool {
	_, err := exec.LookPath("ssh")
	return err == nil
}

// MissingError returns the actionable error used when OpenSSH is absent.
func MissingError(tool string) error {
	if tool == "" {
		tool = "ssh"
	}
	return fmt.Errorf(
		"%s not found — install OpenSSH (Debian/Ubuntu: apt install openssh-client, "+
			"macOS: comes with the system, Windows: winget install OpenSSH.Client)", tool)
}

// Require returns an error unless the named tool ("" means ssh) is available.
func Require(tool string) error {
	if tool == "" {
		tool = "ssh"
	}
	if _, err := exec.LookPath(tool); err != nil {
		return MissingError(tool)
	}
	return nil
}

// ExecError is a non-zero exit of an external tool with captured output.
type ExecError struct {
	Tool   string
	Args   []string
	Stderr string
	Code   int
}

// Error shows the trimmed tool output, falling back to the command line.
func (e *ExecError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = fmt.Sprintf("%s %s failed", e.Tool, strings.Join(e.Args, " "))
	}
	// Keep the message readable: cap at ~800 runes.
	if r := []rune(msg); len(r) > 800 {
		msg = string(r[:800]) + "…"
	}
	return msg
}

// runCode executes a tool with combined stdout+stderr output. Exit code and
// output are returned even on failure; only spawn errors are reported as
// Go errors.
func runCode(dir string, stdin []byte, args ...string) ([]byte, int, error) {
	if len(args) == 0 {
		return nil, -1, errors.New("no arguments")
	}
	tool := filepath.Base(args[0])
	cmd := exec.Command(args[0], args[1:]...)
	if dir != "" {
		cmd.Dir = dir
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err == nil {
		return buf.Bytes(), 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return buf.Bytes(), ee.ExitCode(), nil
	}
	return nil, -1, fmt.Errorf("%s %s: %w", tool, strings.Join(args[1:], " "), err)
}

// run executes args and returns output; a non-zero exit becomes ExecError.
func run(dir string, stdin []byte, args ...string) ([]byte, error) {
	out, code, err := runCode(dir, stdin, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return out, &ExecError{
			Tool:   filepath.Base(args[0]),
			Args:   args[1:],
			Stderr: string(out),
			Code:   code,
		}
	}
	return out, nil
}
