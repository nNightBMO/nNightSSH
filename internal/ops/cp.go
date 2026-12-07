package ops

// cp.go implements `nssh cp <src> <dst>`: local→host, host→local and
// host→host copies through the system scp.

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"nssh/internal/history"
	"nssh/internal/host"
	"nssh/internal/ssh"
	"nssh/internal/textutil"
)

// endpoint is one side of a copy.
type endpoint struct {
	raw    string
	remote bool
	host   string // Resolve request for remote endpoints (name or user@host)
	path   string // remote path, or the raw local path
}

// endpointHostRe matches a host-ish prefix: inventory names and user@host.
var endpointHostRe = regexp.MustCompile(`^[A-Za-z0-9._@-]+$`)

// parseEndpoint classifies one path argument. The inventory lookup decides
// ambiguous `name:path` forms; `user@host:path` and host-like prefixes with
// absolute/~ home paths are remote by scp convention. A single-letter
// prefix (C:\...) stays a local Windows path.
func parseEndpoint(s string, inv func(string) bool) (endpoint, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return endpoint{}, fmt.Errorf("empty path — expected <local-path> or <host>:<remote-path>")
	}
	i := strings.Index(s, ":")
	if i <= 0 {
		return endpoint{raw: s, path: s}, nil
	}
	prefix, rest := s[:i], s[i+1:]
	if rest == "" {
		return endpoint{raw: s, path: s}, nil
	}
	if len(prefix) == 1 && ((prefix[0] >= 'A' && prefix[0] <= 'Z') ||
		(prefix[0] >= 'a' && prefix[0] <= 'z')) {
		return endpoint{raw: s, path: s}, nil // Windows drive
	}
	if strings.ContainsAny(prefix, `/\`) || !endpointHostRe.MatchString(prefix) {
		return endpoint{raw: s, path: s}, nil
	}
	if inv(prefix) || strings.Contains(prefix, "@") ||
		strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, "~") {
		return endpoint{raw: s, remote: true, host: prefix, path: rest}, nil
	}
	return endpoint{raw: s, path: s}, nil
}

// CP copies src to dst via scp and journals the transfer.
func CP(src, dst string, emit func(string)) error {
	if err := ssh.Require("scp"); err != nil {
		return err
	}
	s, err := parseEndpoint(src, inventoryHas)
	if err != nil {
		return err
	}
	d, err := parseEndpoint(dst, inventoryHas)
	if err != nil {
		return err
	}
	if !s.remote && !d.remote {
		return fmt.Errorf("both paths are local — mark the remote side as <host>:<path> " +
			"(inventory name or user@host)")
	}

	emit(fmt.Sprintf("Copying %s → %s", src, dst))
	start := time.Now()

	var args []string
	var spec Spec
	switch {
	case s.remote && !d.remote: // upload
		if spec, err = Resolve(s.host); err != nil {
			return err
		}
		args = append(scpConnArgs(spec), s.path, spec.Target+":"+d.path)

	case !s.remote && d.remote: // download
		if spec, err = Resolve(d.host); err != nil {
			return err
		}
		args = append(scpConnArgs(spec), spec.Target+":"+s.path, d.path)

	default: // host → host, relayed through the local machine (-3)
		if spec, err = Resolve(s.host); err != nil {
			return err
		}
		ds, e := Resolve(d.host)
		if e != nil {
			return e
		}
		if ds.Port != spec.Port {
			emit(fmt.Sprintf("note: scp uses -P %d for both hosts (ports differ: %d vs %d)",
				spec.Port, spec.Port, ds.Port))
		}
		args = append([]string{"-3"}, scpConnArgs(spec)...)
		args = append(args, spec.Target+":"+s.path, ds.Target+":"+d.path)
	}

	err = ssh.SCP(emit, append([]string{"scp"}, args...)...)
	status := statusOf(err, false)
	emit(fmt.Sprintf("--- %s, %s", status, textutil.Duration(time.Since(start))))
	_ = record(spec, history.KindSCP, src+" → "+dst, start, status)
	return err
}

// scpConnArgs renders the connection options scp shares with ssh
// (note: scp uses capital -P for the port).
func scpConnArgs(spec Spec) []string {
	var args []string
	if spec.Identity != "" {
		args = append(args, "-i", spec.Identity)
	}
	if spec.Jump != "" {
		args = append(args, "-J", spec.Jump)
	}
	args = append(args, "-P", fmt.Sprintf("%d", spec.Port))
	return args
}

// inventoryHas reports whether name is an inventory host.
func inventoryHas(name string) bool {
	store, err := host.Load()
	if err != nil {
		return false
	}
	return store.Find(name) != nil
}
