package ssh

import (
	"fmt"
	"strconv"
	"strings"
)

// Target is a parsed quick-connect target: user@host[:port] with optional
// -i (identity), -p (port) and -J (jump) options.
type Target struct {
	User     string
	Host     string
	Port     int
	Identity string
	Jump     string
	Raw      string
}

// String renders user@host:port (user omitted when empty).
func (t Target) String() string {
	s := t.Host
	if t.User != "" {
		s = t.User + "@" + s
	}
	if t.Port > 0 {
		s = fmt.Sprintf("%s:%d", s, t.Port)
	}
	return s
}

// ParseTarget parses quick-connect syntax:
//
//	user@host[:port] [-i identity] [-p port] [-J jump]
//	host[:port] | [ipv6]:port | [ipv6]
//
// The host part must be present; ports are validated to 1-65535.
func ParseTarget(s string) (Target, error) {
	t := Target{Raw: strings.TrimSpace(s)}
	if t.Raw == "" {
		return t, fmt.Errorf("empty target — expected user@host[:port]")
	}
	tokens := strings.Fields(t.Raw)
	var positional []string
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if !strings.HasPrefix(tok, "-") {
			positional = append(positional, tok)
			continue
		}
		// Flag: -i x | -i=x
		name, val, hasVal := strings.Cut(tok, "=")
		need := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 >= len(tokens) {
				return "", fmt.Errorf("flag %s requires a value", name)
			}
			i++
			return tokens[i], nil
		}
		switch name {
		case "-i", "--identity":
			v, err := need()
			if err != nil {
				return t, err
			}
			t.Identity = v
		case "-p", "--port":
			v, err := need()
			if err != nil {
				return t, err
			}
			p, err := strconv.Atoi(v)
			if err != nil || p < 1 || p > 65535 {
				return t, fmt.Errorf("invalid port %q (1-65535)", v)
			}
			t.Port = p
		case "-J", "--jump":
			v, err := need()
			if err != nil {
				return t, err
			}
			t.Jump = v
		default:
			return t, fmt.Errorf("unknown option %s — supported: -i, -p, -J", name)
		}
	}
	if len(positional) == 0 {
		return t, fmt.Errorf("missing host in %q — expected user@host[:port]", t.Raw)
	}
	if len(positional) > 1 {
		return t, fmt.Errorf("unexpected extra argument %q in %q", positional[1], t.Raw)
	}
	user, hostpart, err := splitUserHost(positional[0])
	if err != nil {
		return t, err
	}
	t.User = user
	host, port, err := splitHostPort(hostpart)
	if err != nil {
		return t, err
	}
	t.Host = host
	if port > 0 {
		if t.Port != 0 && t.Port != port {
			return t, fmt.Errorf("conflicting ports: %d and %d", t.Port, port)
		}
		t.Port = port
	}
	if t.Host == "" {
		return t, fmt.Errorf("empty host in %q", t.Raw)
	}
	return t, nil
}

func splitUserHost(s string) (user, host string, err error) {
	if i := strings.LastIndex(s, "@"); i >= 0 {
		user = s[:i]
		host = s[i+1:]
		if user == "" {
			return "", "", fmt.Errorf("empty user in %q", s)
		}
		if strings.Contains(user, ":") {
			return "", "", fmt.Errorf("invalid user %q", user)
		}
		return user, host, nil
	}
	return "", s, nil
}

func splitHostPort(s string) (host string, port int, err error) {
	if strings.HasPrefix(s, "[") {
		// Bracketed IPv6: [::1] or [::1]:2222
		end := strings.Index(s, "]")
		if end < 0 {
			return "", 0, fmt.Errorf("unterminated IPv6 literal %q", s)
		}
		host = s[1:end]
		rest := s[end+1:]
		switch {
		case rest == "":
		case strings.HasPrefix(rest, ":"):
			p, e := strconv.Atoi(rest[1:])
			if e != nil || p < 1 || p > 65535 {
				return "", 0, fmt.Errorf("invalid port in %q", s)
			}
			port = p
		default:
			return "", 0, fmt.Errorf("unexpected trailing %q in %q", rest, s)
		}
		return host, port, nil
	}
	// host:port only when there is exactly one colon (IPv4 or name);
	// bare IPv6 with multiple colons is taken as a whole host.
	if c := strings.Count(s, ":"); c == 1 {
		h, p, ok := strings.Cut(s, ":")
		n, e := strconv.Atoi(p)
		if !ok || e != nil || n < 1 || n > 65535 {
			return "", 0, fmt.Errorf("invalid port %q in %q", p, s)
		}
		return h, n, nil
	}
	return s, 0, nil
}
