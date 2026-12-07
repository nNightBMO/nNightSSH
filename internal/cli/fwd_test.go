package cli

import "testing"

func TestParseForwardSpec(t *testing.T) {
	cases := []struct {
		in   string
		want struct{ Type, Listen, Target string }
		ok   bool
	}{
		{in: "local:127.0.0.1:5432:localhost:5432", want: struct{ Type, Listen, Target string }{"local", "127.0.0.1:5432", "localhost:5432"}, ok: true},
		{in: "local:5432:localhost:5432", want: struct{ Type, Listen, Target string }{"local", "5432", "localhost:5432"}, ok: true},
		{in: "remote:0.0.0.0:8080:127.0.0.1:80", want: struct{ Type, Listen, Target string }{"remote", "0.0.0.0:8080", "127.0.0.1:80"}, ok: true},
		{in: "dynamic:127.0.0.1:1080", want: struct{ Type, Listen, Target string }{"dynamic", "127.0.0.1:1080", ""}, ok: true},
		{in: "dynamic:1080", want: struct{ Type, Listen, Target string }{"dynamic", "1080", ""}, ok: true},
		{in: "local:5432", ok: false},
		{in: "weird:1:2:3:4", ok: false},
		{in: "local", ok: false},
	}
	for _, c := range cases {
		got, err := parseForwardSpec(c.in)
		if c.ok {
			if err != nil {
				t.Errorf("%q: %v", c.in, err)
				continue
			}
			if got.Type != c.want.Type || got.Listen != c.want.Listen || got.Target != c.want.Target {
				t.Errorf("%q = %+v, want %+v", c.in, got, c.want)
			}
		} else if err == nil {
			t.Errorf("%q: want error, got %+v", c.in, got)
		}
	}
}
