// Package scan finds SSH services on the local network: it plans which
// address ranges to sweep, probes them with a TCP connect and reads the
// SSH identification banner of everything that answers — so only real
// sshd instances are reported, not just open ports.
package scan

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Scope selects which networks are swept.
type Scope string

const (
	// ScopeLAN sweeps the subnet of the interface holding the default
	// route — the "local network" of everyday use.
	ScopeLAN Scope = "lan"
	// ScopeAll sweeps the subnet of every up non-loopback interface:
	// LAN, Wi-Fi, VPN, docker bridges and so on.
	ScopeAll Scope = "all"
)

const (
	// MaxHostsPerNet caps an auto-discovered subnet so a /16 never turns
	// into a multi-minute sweep (the plan carries a note when it kicks in).
	MaxHostsPerNet = 1024
	// MaxExplicitTargets caps a range given by hand on the CLI.
	MaxExplicitTargets = 4096
	// maxBanner is how much of the server identification is read.
	maxBanner = 512
)

// DefaultPorts are the ports an SSH service is usually listening on.
var DefaultPorts = []int{22, 2222, 2022, 2200}

// PortsList renders the probed ports for the UI: "22, 2222, 2022, 2200".
func PortsList() string {
	parts := make([]string, len(DefaultPorts))
	for i, p := range DefaultPorts {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ", ")
}

// Result is one open SSH port found on the network.
type Result struct {
	IP      string
	Port    int
	Banner  string        // "SSH-2.0-OpenSSH_9.6p1"
	Latency time.Duration // connect + banner read
}

// Target renders the quick-connect form "192.168.1.10:2222".
func (r Result) Target() string {
	return net.JoinHostPort(r.IP, strconv.Itoa(r.Port))
}

// Server renders the banner without the protocol prefix: "OpenSSH_9.6p1".
func (r Result) Server() string {
	s := strings.TrimPrefix(r.Banner, "SSH-2.0-")
	s = strings.TrimPrefix(s, "SSH-1.99-")
	return s
}

// Plan is the work list of one sweep.
type Plan struct {
	Scope   Scope
	Nets    []string // swept networks, "192.168.1.0/24"
	Notes   []string // human notes: truncated ranges, skipped networks
	Targets []string // IPs to probe, in order
}

// PlanFor expands the local networks of the scope into probe targets.
func PlanFor(scope Scope) (Plan, error) {
	nets, err := localNets(scope)
	if err != nil {
		return Plan{}, err
	}
	if len(nets) == 0 {
		return Plan{}, fmt.Errorf(
			"no private IPv4 network found on this machine — probe a range by hand: nssh scan --target 10.0.0.0/24")
	}
	p := Plan{Scope: scope}
	seen := map[string]bool{}
	for _, n := range nets {
		key := netString(n)
		if seen[key] {
			continue
		}
		seen[key] = true
		ips, note := expandNet(n, MaxHostsPerNet)
		p.Nets = append(p.Nets, key)
		if note != "" {
			p.Notes = append(p.Notes, note)
		}
		p.Targets = append(p.Targets, ips...)
	}
	return p, nil
}

// PlanForTargets builds a plan from an explicit list such as
// "192.168.1.10,10.0.0.0/30" (used by --target).
func PlanForTargets(spec string) (Plan, error) {
	p := Plan{Scope: "targets"}
	seen := map[string]bool{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			_, n, err := net.ParseCIDR(part)
			if err != nil {
				return Plan{}, fmt.Errorf("invalid range %q — expected e.g. 192.168.1.0/24", part)
			}
			if n.IP.To4() == nil {
				return Plan{}, fmt.Errorf("IPv6 range %q is not supported yet", part)
			}
			if seen[n.String()] {
				continue
			}
			seen[n.String()] = true
			ips, note := expandNet(n, MaxExplicitTargets)
			p.Nets = append(p.Nets, n.String())
			if note != "" {
				p.Notes = append(p.Notes, note)
			}
			p.Targets = append(p.Targets, ips...)
			continue
		}
		ip := net.ParseIP(part)
		if ip == nil || ip.To4() == nil {
			return Plan{}, fmt.Errorf("invalid address %q — expected an IPv4 address or range", part)
		}
		addr := ip.To4().String()
		if seen[addr] {
			continue
		}
		seen[addr] = true
		p.Nets = append(p.Nets, addr)
		p.Targets = append(p.Targets, addr)
	}
	if len(p.Targets) == 0 {
		return Plan{}, fmt.Errorf("no targets — pass a list such as --target 192.168.1.0/24")
	}
	return p, nil
}

// netString renders a network in canonical form (host bits cleared), so
// 192.168.100.85/24 displays as 192.168.100.0/24.
func netString(n *net.IPNet) string {
	if ip4 := n.IP.To4(); ip4 != nil {
		if m := ip4.Mask(n.Mask); m != nil {
			return (&net.IPNet{IP: m, Mask: n.Mask}).String()
		}
	}
	return n.String()
}

// localNets returns the private IPv4 networks of the requested scope.
func localNets(scope Scope) ([]*net.IPNet, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	if scope == ScopeLAN {
		if ip := defaultRouteIP(); ip != nil {
			if ifi, n := ifaceNetOf(ifaces, ip); n != nil && n.IP.IsPrivate() &&
				ifi != nil && ifi.Flags&net.FlagPointToPoint == 0 {
				return []*net.IPNet{n}, nil
			}
		}
		// No usable default route — or the route leaves through a
		// point-to-point link (a VPN hands out a single address, never
		// the network the devices sit on): fall back to every private
		// network below, which is the same thing on a machine with one
		// real interface.
	}
	var out []*net.IPNet
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil {
				continue
			}
			ip := ipnet.IP.To4()
			// Never sweep a public range by accident, and skip APIPA.
			if !ip.IsPrivate() || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, &net.IPNet{IP: ip, Mask: ipnet.Mask})
		}
	}
	return out, nil
}

// defaultRouteIP returns the source address the kernel would use for the
// default route. A UDP "connect" only performs a route lookup, it never
// sends a packet.
func defaultRouteIP() net.IP {
	c, err := net.DialTimeout("udp", "8.8.8.8:53", time.Second)
	if err != nil {
		return nil
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.IPAddr); ok {
		return a.IP
	}
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return a.IP
	}
	return nil
}

// ifaceNetOf returns the interface and the network that own ip.
func ifaceNetOf(ifaces []net.Interface, ip net.IP) (*net.Interface, *net.IPNet) {
	for i := range ifaces {
		ifi := &ifaces[i]
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok || !ipnet.IP.Equal(ip) {
				continue
			}
			return ifi, &net.IPNet{IP: ip, Mask: ipnet.Mask}
		}
	}
	return nil, nil
}

// expandNet lists the host addresses of a network, capped at max entries
// (with a note when the cap truncates it). The network address is derived
// from the mask, so a source address with host bits set (10.0.0.5/24)
// still expands to 10.0.0.1…10.0.0.254.
func expandNet(n *net.IPNet, max uint64) ([]string, string) {
	ip4 := n.IP.To4()
	if ip4 == nil || len(n.Mask) != net.IPv4len {
		return nil, ""
	}
	base4 := ip4.Mask(n.Mask)
	if base4 == nil {
		return nil, ""
	}
	ones, bits := n.Mask.Size()
	if bits != 32 {
		return nil, ""
	}
	network := &net.IPNet{IP: base4, Mask: n.Mask}
	total := uint64(1) << uint(32-ones)
	// Hosts in the network: /31 and /32 have no network/broadcast pair.
	want := total
	if ones < 31 {
		want = total - 2
	}
	var note string
	if want > max {
		note = fmt.Sprintf("%s holds %d addresses — sweeping the first %d", network, want, max)
		want = max
	}
	base := uint64(binary.BigEndian.Uint32(base4))
	first := uint64(1) // never probe the network address
	if ones >= 31 {
		first = 0
	}
	out := make([]string, 0, want)
	for i := first; uint64(len(out)) < want && i < total; i++ {
		out = append(out, net.IP(binary.BigEndian.AppendUint32(nil, uint32(base+i))).String())
	}
	return out, note
}

// Options tune a sweep.
type Options struct {
	Ports   []int
	Timeout time.Duration // per TCP connect
	Workers int
}

// DefaultOptions: the common SSH ports, a connect timeout generous
// enough for a sleeping Wi-Fi device to wake up, and a worker pool large
// enough to finish a /24 in a few seconds.
func DefaultOptions() Options {
	return Options{
		Ports:   append([]int(nil), DefaultPorts...),
		Timeout: 500 * time.Millisecond,
		Workers: 128,
	}
}

// Stats summarises a finished sweep.
type Stats struct {
	Targets int
	Probes  int
	Found   int
	Elapsed time.Duration
}

// EventKind discriminates the events a sweep reports.
type EventKind int

const (
	// EventFound reports one open SSH port.
	EventFound EventKind = iota
	// EventProgress reports probe counters.
	EventProgress
	// EventDone reports the final statistics (always last).
	EventDone
)

// Event is what Run reports while it sweeps.
type Event struct {
	Kind   EventKind
	Result Result
	Done   int // probes finished so far (EventProgress)
	Total  int
	Stats  Stats
}

type probe struct {
	ip   string
	port int
}

// Run probes every target on every port and reports what it finds.
// Cancelling ctx stops the sweep: no event is emitted afterwards and the
// returned statistics reflect only the probes that actually ran.
func Run(ctx context.Context, targets []string, opt Options, emit func(Event)) Stats {
	if opt.Workers <= 0 {
		opt.Workers = 128
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 500 * time.Millisecond
	}
	if len(opt.Ports) == 0 {
		opt.Ports = DefaultPorts
	}
	total := len(targets) * len(opt.Ports)
	start := time.Now()

	var (
		emitMu sync.Mutex
		mu     sync.Mutex // guards Found
		found  int
		probes int64
	)
	report := func(ev Event) {
		if emit == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		emit(ev)
	}

	jobs := make(chan probe)
	var wg sync.WaitGroup
	worker := func() {
		defer wg.Done()
		for pr := range jobs {
			if ctx.Err() != nil {
				return
			}
			if res, ok := probeSSH(pr.ip, pr.port, opt.Timeout); ok {
				mu.Lock()
				found++
				mu.Unlock()
				report(Event{Kind: EventFound, Result: res})
			}
			n := atomic.AddInt64(&probes, 1)
			// Progress every 8 probes keeps the UI alive without one
			// message per address.
			if n%8 == 0 || n == int64(total) {
				report(Event{Kind: EventProgress, Done: int(n), Total: total})
			}
		}
	}
	for w := 0; w < opt.Workers; w++ {
		wg.Add(1)
		go worker()
	}
	go func() {
		defer close(jobs)
		for _, t := range targets {
			for _, p := range opt.Ports {
				select {
				case jobs <- probe{ip: t, port: p}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	st := Stats{
		Targets: len(targets),
		Probes:  int(atomic.LoadInt64(&probes)),
		Found:   found,
		Elapsed: time.Since(start),
	}
	report(Event{Kind: EventDone, Stats: st, Done: st.Probes, Total: total})
	return st
}

// probeSSH connects to ip:port and reads the SSH identification string.
// A port that is open but does not speak SSH is not a hit.
func probeSSH(ip string, port int, timeout time.Duration) (Result, bool) {
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), timeout)
	if err != nil {
		return Result{}, false
	}
	defer conn.Close()
	// Provoke the identification string first: RFC 4253 wants both sides
	// to send one as soon as the connection is up, but a few embedded
	// servers wait for the client before speaking. An echo service would
	// copy our own line back — that is filtered out below.
	_, _ = conn.Write([]byte("SSH-2.0-nssh\r\n"))
	_ = conn.SetReadDeadline(time.Now().Add(timeout))

	var b []byte
	tmp := make([]byte, 256)
	for len(b) < maxBanner {
		n, err := conn.Read(tmp)
		if n > 0 {
			b = append(b, tmp[:n]...)
			if bytes.IndexByte(b, '\n') >= 0 || len(b) >= maxBanner {
				break
			}
		}
		if err != nil {
			break
		}
	}
	line := strings.TrimRight(string(b), "\r\n")
	if !strings.HasPrefix(line, "SSH-") || line == "SSH-2.0-nssh" {
		return Result{}, false
	}
	return Result{IP: ip, Port: port, Banner: line, Latency: time.Since(start)}, true
}

// Sort orders results by address, then port.
func Sort(rs []Result) {
	sort.Slice(rs, func(i, j int) bool {
		a, b := ipUint(net.ParseIP(rs[i].IP)), ipUint(net.ParseIP(rs[j].IP))
		if a != b {
			return a < b
		}
		return rs[i].Port < rs[j].Port
	})
}

func ipUint(ip net.IP) uint32 {
	if v := ip.To4(); v != nil {
		return binary.BigEndian.Uint32(v)
	}
	return 0
}
