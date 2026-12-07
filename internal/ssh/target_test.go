package ssh

import (
	"strings"
	"testing"
)

func TestParseTarget(t *testing.T) {
	cases := []struct {
		in   string
		want Target
		err  string
	}{
		{in: "example.com", want: Target{Host: "example.com", Raw: "example.com"}},
		{in: "deploy@10.0.0.5", want: Target{User: "deploy", Host: "10.0.0.5"}},
		{in: "deploy@10.0.0.5:2222", want: Target{User: "deploy", Host: "10.0.0.5", Port: 2222}},
		{in: "example.com:2200", want: Target{Host: "example.com", Port: 2200}},
		{in: "user@[fe80::1]:2200", want: Target{User: "user", Host: "fe80::1", Port: 2200}},
		{in: "[fe80::1]", want: Target{Host: "fe80::1"}},
		{in: "fe80::1", want: Target{Host: "fe80::1"}}, // bare IPv6, no port
		{in: "deploy@example.com -i ~/.ssh/key", want: Target{User: "deploy", Host: "example.com", Identity: "~/.ssh/key"}},
		{in: "host -p 2200", want: Target{Host: "host", Port: 2200}},
		{in: "host:2200 -p 2200", want: Target{Host: "host", Port: 2200}}, // consistent dup
		{in: "host -J bastion", want: Target{Host: "host", Jump: "bastion"}},
		{in: "host -i=key", want: Target{Host: "host", Identity: "key"}},
		{in: "", err: "empty target"},
		{in: "  ", err: "empty target"},
		{in: "-p 22", err: "missing host"},
		{in: "a b", err: "unexpected extra argument"},
		{in: "@host", err: "empty user"},
		{in: "host:0", err: "invalid port"},
		{in: "host:70000", err: "invalid port"},
		{in: "host -p nope", err: "invalid port"},
		{in: "host -x", err: "unknown option"},
		{in: "host -i", err: "requires a value"},
		{in: "host:2200 -p 3300", err: "conflicting ports"},
		{in: "[fe80::1", err: "unterminated IPv6"},
		{in: "[fe80::1]x", err: "unexpected trailing"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			got, err := ParseTarget(tc.in)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want containing %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.User != tc.want.User || got.Host != tc.want.Host ||
				got.Port != tc.want.Port || got.Identity != tc.want.Identity ||
				got.Jump != tc.want.Jump {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTargetString(t *testing.T) {
	cases := []struct {
		t    Target
		want string
	}{
		{Target{Host: "h"}, "h"},
		{Target{User: "u", Host: "h"}, "u@h"},
		{Target{Host: "h", Port: 22}, "h:22"},
		{Target{User: "u", Host: "h", Port: 2222}, "u@h:2222"},
	}
	for _, tc := range cases {
		if got := tc.t.String(); got != tc.want {
			t.Errorf("%+v.String() = %q, want %q", tc.t, got, tc.want)
		}
	}
}
