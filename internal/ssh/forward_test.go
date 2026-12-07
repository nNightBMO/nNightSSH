package ssh

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForwardSpecFlag(t *testing.T) {
	cases := []struct {
		spec ForwardSpec
		want string
		ok   bool
	}{
		{ForwardSpec{"local", "127.0.0.1:5432", "localhost:5432"}, "-L127.0.0.1:5432:localhost:5432", true},
		{ForwardSpec{"remote", "0.0.0.0:8080", "127.0.0.1:80"}, "-R0.0.0.0:8080:127.0.0.1:80", true},
		{ForwardSpec{"dynamic", "127.0.0.1:1080", ""}, "-D127.0.0.1:1080", true},
		{ForwardSpec{"dynamic", "1080", ""}, "-D1080", true},
		{ForwardSpec{"nope", "127.0.0.1:1", "a:1"}, "", false},
		{ForwardSpec{"local", "", "a:1"}, "", false},
		{ForwardSpec{"local", "127.0.0.1:1", ""}, "", false},
	}
	for _, c := range cases {
		got, err := c.spec.Flag()
		if c.ok && err != nil {
			t.Errorf("%+v: unexpected error %v", c.spec, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%+v: want error", c.spec)
		}
		if got != c.want {
			t.Errorf("%+v = %q, want %q", c.spec, got, c.want)
		}
	}
}

func TestFwdStateRoundtrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	st := &FwdState{
		Host:   "prod-web",
		Target: "deploy@10.0.0.5",
		Pid:    999999999, // above pid_max: never alive
		Flags:  []string{"-L127.0.0.1:5432:localhost:5432"},
	}
	path, err := fwdStatePath(st.Host)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveFwdState(path, st); err != nil {
		t.Fatal(err)
	}
	got, err := LoadFwdStateByLabel("prod-web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Pid != 999999999 || got.Host != "prod-web" || len(got.Flags) != 1 {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	if got.Alive() {
		t.Error("pid 4242 should not be alive (or is — flaky)")
	}
	if err := RemoveFwdState("prod-web"); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFwdStateByLabel("prod-web"); err == nil {
		t.Error("state should be gone")
	}
}

func TestWriteConfigBlockIdempotent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	// User content with CRLF must survive rewrites.
	user := "Host mine\r\n  HostName 1.2.3.4\r\n"
	path, err := SshConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}

	block1 := ConfigBlock([]string{"Host nssh-a\n  HostName a.example"})
	if err := WriteConfigBlock(block1); err != nil {
		t.Fatal(err)
	}
	block2 := ConfigBlock([]string{"Host nssh-b\n  HostName b.example"})
	if err := WriteConfigBlock(block2); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "nssh-a") {
		t.Error("old block not replaced")
	}
	if !strings.Contains(text, "nssh-b") {
		t.Error("new block missing")
	}
	if !strings.Contains(text, "Host mine") {
		t.Error("user config lost")
	}
	if strings.Count(text, ConfigMarkStart) != 1 || strings.Count(text, ConfigMarkEnd) != 1 {
		t.Errorf("markers not unique:\n%s", text)
	}
}
