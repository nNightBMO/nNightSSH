package ssh

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// RunInteractive runs a tool with the process terminal attached (raw
// passthrough). Used for interactive ssh sessions from the CLI.
func RunInteractive(args ...string) error {
	if len(args) == 0 {
		return errors.New("no arguments")
	}
	if err := Require(args[0]); err != nil {
		return err
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return &ExecError{
			Tool:   args[0],
			Args:   args[1:],
			Stderr: "",
			Code:   ee.ExitCode(),
		}
	}
	return fmt.Errorf("%s: %w", args[0], err)
}

// lineWriter forwards complete lines to emit as they arrive, preserving
// interleaving of stdout and stderr and keeping partial lines until the
// stream ends.
type lineWriter struct {
	mu    sync.Mutex
	emit  func(string)
	buf   []byte
	flush func(string)
}

func newLineWriter(emit func(string)) *lineWriter {
	return &lineWriter{emit: emit}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := strings.IndexByte(string(w.buf), '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSuffix(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		w.emit(line)
	}
	return len(p), nil
}

// Close flushes any trailing partial line.
func (w *lineWriter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emit(strings.TrimSuffix(string(w.buf), "\r"))
		w.buf = nil
	}
}

// ExecStream runs a tool with streaming combined output: every complete
// line is passed to emit as soon as it arrives. The returned error is an
// *ExecError on non-zero exit.
func ExecStream(emit func(string), args ...string) error {
	if len(args) == 0 {
		return errors.New("no arguments")
	}
	if err := Require(args[0]); err != nil {
		return err
	}
	cmd := exec.Command(args[0], args[1:]...)
	// Inherit stdin so passphrase/host-key prompts stay answerable when
	// attached to a real terminal.
	cmd.Stdin = os.Stdin
	w := newLineWriter(emit)
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	w.Close()
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return &ExecError{Tool: args[0], Args: args[1:], Code: ee.ExitCode()}
	}
	return fmt.Errorf("%s: %w", args[0], err)
}

// ScanLines is a small helper for tests: splits reader output into lines.
func ScanLines(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out, sc.Err()
}
