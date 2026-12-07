package ops

import (
	"strings"
	"testing"

	"nssh/internal/host"
	"nssh/internal/testutil"
)

func TestResolveInventory(t *testing.T) {
	testutil.IsolateConfig(t)
	store, err := host.Load()
	if err != nil {
		t.Fatal(err)
	}
	// proxy_jump must reference an existing inventory host.
	if err := store.Upsert(host.Normalize(host.Host{
		Name: "bastion", Hostname: "10.0.0.1", User: "admin", Port: 22,
	})); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(host.Normalize(host.Host{
		Name: "prod", Hostname: "10.0.0.5", User: "deploy", Port: 2222,
		Identity: "~/.ssh/key", ProxyJump: "bastion",
	})); err != nil {
		t.Fatal(err)
	}
	spec, err := Resolve("prod")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Name != "prod" || spec.Hostname != "10.0.0.5" || spec.User != "deploy" ||
		spec.Port != 2222 {
		t.Fatalf("spec = %+v", spec)
	}
	if spec.Target != "deploy@10.0.0.5" {
		t.Errorf("target = %q", spec.Target)
	}
	if !strings.Contains(spec.Display(), "prod (deploy@10.0.0.5:2222)") {
		t.Errorf("display = %q", spec.Display())
	}
	// sshArgs must expand ~ and carry identity, port and jump.
	args := sshArgs(spec)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-p 2222") || !strings.Contains(joined, "-J bastion") ||
		!strings.Contains(joined, "-- deploy@10.0.0.5") {
		t.Errorf("args = %v", args)
	}
	if !strings.Contains(joined, "-i /") || strings.Contains(joined, "~/") {
		t.Errorf("~ not expanded: %v", args)
	}
}

func TestResolveQuickTarget(t *testing.T) {
	testutil.IsolateConfig(t)
	spec, err := Resolve("root@192.168.1.10:2200")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Name != "" {
		t.Errorf("quick target must not carry inventory name: %q", spec.Name)
	}
	if spec.Hostname != "192.168.1.10" || spec.User != "root" || spec.Port != 2200 {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestResolveErrors(t *testing.T) {
	testutil.IsolateConfig(t)
	for _, in := range []string{"", "  ", "-p", "a b"} {
		if _, err := Resolve(in); err == nil {
			t.Errorf("Resolve(%q): expected error", in)
		}
	}
}

func TestStatusOf(t *testing.T) {
	if statusOf(nil, false) != "ok" {
		t.Error("nil should be ok")
	}
	if statusOf(nil, true) != "interrupted" {
		t.Error("interrupted flag should win")
	}
}
