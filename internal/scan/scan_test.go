package scan

import (
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// startServer accepts connections on 127.0.0.1:0. When banner is not
// empty it is written to every client, otherwise the connection is held
// open until the client gives up.
func startServer(t *testing.T, banner string) (string, int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if banner != "" {
					_, _ = c.Write([]byte(banner))
				}
				// Give the client time to read (or to time out).
				time.Sleep(600 * time.Millisecond)
			}(c)
		}
	}()
	_, port, err := net.SplitHostPort(l.Addr().String())
	if err != nil {
		t.Fatalf("addr: %v", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatalf("port %q: %v", port, err)
	}
	return "127.0.0.1", n
}

func TestProbeSSHReadsBanner(t *testing.T) {
	ip, port := startServer(t, "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu0.6\r\n")
	res, ok := probeSSH(ip, port, time.Second)
	if !ok {
		t.Fatal("an SSH banner must be found")
	}
	if res.Banner != "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu0.6" {
		t.Fatalf("banner = %q", res.Banner)
	}
	if res.Server() != "OpenSSH_9.6p1 Ubuntu-3ubuntu0.6" {
		t.Fatalf("server = %q", res.Server())
	}
	if res.Target() != "127.0.0.1:"+strconv.Itoa(port) {
		t.Fatalf("target = %q", res.Target())
	}
	if res.Latency <= 0 {
		t.Fatal("latency must be measured")
	}
}

func TestProbeSSHIgnoresNonSSH(t *testing.T) {
	// A port that speaks HTTP is open, but it is not an SSH service.
	ip, port := startServer(t, "HTTP/1.1 400 Bad Request\r\n\r\n")
	if _, ok := probeSSH(ip, port, time.Second); ok {
		t.Fatal("an HTTP service must not count as SSH")
	}
	// A silent open port times out and is not a hit either.
	ip, port = startServer(t, "")
	if _, ok := probeSSH(ip, port, 200*time.Millisecond); ok {
		t.Fatal("a silent port must not count as SSH")
	}
}

func TestRunReportsFoundAndStats(t *testing.T) {
	ip, port := startServer(t, "SSH-2.0-dropbear_2022.83\r\n")
	var kinds []EventKind
	var found []Result
	st := Run(context.Background(), []string{ip}, Options{
		Ports:   []int{port, port + 1}, // second port is closed
		Timeout: 300 * time.Millisecond,
		Workers: 4,
	}, func(ev Event) {
		kinds = append(kinds, ev.Kind)
		if ev.Kind == EventFound {
			found = append(found, ev.Result)
		}
	})
	if len(found) != 1 {
		t.Fatalf("found %d results, want 1", len(found))
	}
	if found[0].Port != port {
		t.Fatalf("port = %d, want %d", found[0].Port, port)
	}
	if st.Found != 1 || st.Probes != 2 || st.Targets != 1 {
		t.Fatalf("stats = %+v", st)
	}
	if len(kinds) == 0 || kinds[len(kinds)-1] != EventDone {
		t.Fatalf("the last event must be EventDone, got %v", kinds)
	}
}

func TestRunHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st := Run(ctx, []string{"10.255.255.1", "10.255.255.2"}, Options{
		Ports:   []int{22, 2222},
		Timeout: 100 * time.Millisecond,
		Workers: 2,
	}, nil)
	if st.Probes != 0 {
		t.Fatalf("a cancelled sweep must not probe, got %d probes", st.Probes)
	}
}

func TestExpandNet(t *testing.T) {
	_, n, err := net.ParseCIDR("192.168.1.0/30")
	if err != nil {
		t.Fatal(err)
	}
	ips, note := expandNet(n, MaxHostsPerNet)
	if note != "" {
		t.Fatalf("a small net must not be truncated: %q", note)
	}
	if len(ips) != 2 || ips[0] != "192.168.1.1" || ips[1] != "192.168.1.2" {
		t.Fatalf("/30 → %v (network and broadcast must be skipped)", ips)
	}

	_, n, err = net.ParseCIDR("10.0.0.5/32")
	if err != nil {
		t.Fatal(err)
	}
	ips, _ = expandNet(n, MaxHostsPerNet)
	if len(ips) != 1 || ips[0] != "10.0.0.5" {
		t.Fatalf("/32 → %v", ips)
	}

	_, n, err = net.ParseCIDR("10.0.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	ips, note = expandNet(n, MaxHostsPerNet)
	if len(ips) != MaxHostsPerNet {
		t.Fatalf("truncated net → %d addresses, want %d", len(ips), MaxHostsPerNet)
	}
	if note == "" || !strings.Contains(note, "sweeping the first") {
		t.Fatalf("a truncated net must carry a note, got %q", note)
	}

	// A network whose IP still carries host bits (as returned by the OS
	// for the local interface) must expand from the masked base — before
	// this, 192.168.100.85/24 swept .86… and wrapped past .255.
	n = &net.IPNet{IP: net.ParseIP("192.168.100.85"), Mask: net.CIDRMask(24, 32)}
	ips, _ = expandNet(n, MaxHostsPerNet)
	if len(ips) != 254 || ips[0] != "192.168.100.1" || ips[253] != "192.168.100.254" {
		t.Fatalf("host-bit network expanded wrong: first=%q last=%q n=%d",
			ips[0], ips[len(ips)-1], len(ips))
	}
	if got := netString(n); got != "192.168.100.0/24" {
		t.Fatalf("netString = %q, want 192.168.100.0/24", got)
	}
}

func TestPlanForTargets(t *testing.T) {
	p, err := PlanForTargets("127.0.0.1, 10.0.0.0/30")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Nets) != 2 {
		t.Fatalf("nets = %v", p.Nets)
	}
	want := []string{"127.0.0.1", "10.0.0.1", "10.0.0.2"}
	if len(p.Targets) != len(want) {
		t.Fatalf("targets = %v, want %v", p.Targets, want)
	}
	for i, w := range want {
		if p.Targets[i] != w {
			t.Fatalf("targets[%d] = %s, want %s", i, p.Targets[i], w)
		}
	}
	// duplicates collapse
	p, err = PlanForTargets("192.168.0.1,192.168.0.1")
	if err != nil || len(p.Targets) != 1 {
		t.Fatalf("dedupe failed: %v %v", p.Targets, err)
	}
	if _, err := PlanForTargets("nope"); err == nil {
		t.Fatal("an invalid target must be rejected")
	}
	if _, err := PlanForTargets(""); err == nil {
		t.Fatal("an empty target list must be rejected")
	}
}

func TestSort(t *testing.T) {
	rs := []Result{
		{IP: "192.168.1.100", Port: 22},
		{IP: "192.168.1.2", Port: 2222},
		{IP: "192.168.1.2", Port: 22},
	}
	Sort(rs)
	if rs[0].IP != "192.168.1.2" || rs[0].Port != 22 ||
		rs[1].Port != 2222 || rs[2].IP != "192.168.1.100" {
		t.Fatalf("not sorted numerically: %+v", rs)
	}
}
