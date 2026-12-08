package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"

	"nssh/internal/ssh"
)

// isTerminal reports whether stdin is an interactive terminal.
func isTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// prompt asks a line from stdin with an optional default value shown as [x].
// An empty line returns the default.
func prompt(r *bufio.Reader, label, def string) (string, error) {
	if def != "" {
		fmt.Printf("%s [%s]: ", label, def)
	} else {
		fmt.Printf("%s: ", label)
	}
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return def, nil
	}
	return line, nil
}

// promptInt asks for an integer within [1, 65535]; empty line returns def.
func promptInt(r *bufio.Reader, label string, def int) (int, error) {
	for {
		s, err := prompt(r, label, strconv.Itoa(def))
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 || n > 65535 {
			fmt.Println("  please enter a number between 1 and 65535")
			continue
		}
		return n, nil
	}
}

// confirm asks a y/N question; non-empty input decides, default is no.
func confirm(r *bufio.Reader, label string) (bool, error) {
	s, err := prompt(r, label+" [y/N]", "")
	if err != nil {
		return false, err
	}
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "y" || s == "yes", nil
}

// maxPassphraseAttempts bounds the hidden passphrase prompt.
const maxPassphraseAttempts = 3

// promptPassphrase asks for the passphrase of an encrypted key with the
// input hidden, and asks again when it does not unlock the key. attempt
// performs the pending operation; it must report ErrPassphraseRequired or
// ErrWrongPassphrase while the passphrase does not fit.
//
// Without a terminal (scripts, CI) there is nothing to ask: the error then
// explains how to unlock the key non-interactively.
func promptPassphrase(key string, attempt func(passphrase string) error) error {
	if !isTerminal() {
		return fmt.Errorf(
			"%s is encrypted and no terminal is available to ask for its passphrase — "+
				"unlock it first: ssh-keygen -p -P <passphrase> -N '' -f %s", key, key)
	}
	fd := int(os.Stdin.Fd())
	for i := 0; i < maxPassphraseAttempts; i++ {
		label := "Passphrase for " + key + ": "
		if i > 0 {
			label = "Wrong passphrase for " + key + " — try again: "
		}
		fmt.Print(label)
		b, err := term.ReadPassword(fd)
		fmt.Println()
		if err != nil {
			return fmt.Errorf("read the passphrase: %w", err)
		}
		err = attempt(string(b))
		if err == nil {
			return nil
		}
		if !errors.Is(err, ssh.ErrPassphraseRequired) && !errors.Is(err, ssh.ErrWrongPassphrase) {
			return err
		}
	}
	return fmt.Errorf("%s: too many wrong passphrase attempts — nothing was changed", key)
}

// splitCSV splits a comma-separated list, trimming blanks.
func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
