package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/scan"
)

// scanPhase is the lifecycle of one sweep.
type scanPhase int

const (
	scanPhaseIdle     scanPhase = iota // never started (or failed to plan)
	scanPhasePlanning                  // resolving local networks
	scanPhaseRunning                   // probing
	scanPhaseDone                      // finished (or cancelled)
)

// scanPlanMsg carries the resolved work list (networks + targets).
type scanPlanMsg struct {
	plan scan.Plan
	err  error
}

// scanEventMsg carries one event of the running sweep. ch identifies the
// sweep it belongs to, so events of an abandoned run are dropped.
type scanEventMsg struct {
	ch chan scan.Event
	ev scan.Event
}

// scanClosedMsg means the sweep goroutine finished (found or cancelled).
type scanClosedMsg struct {
	ch chan scan.Event
}

// scanPanel is the network sweep embedded in the Quick connect screen: it
// plans a sweep (ScopeLAN or ScopeAll), reports progress, lists the SSH
// services it finds and hands a selected host back to the input line.
type scanPanel struct {
	scope   scan.Scope
	phase   scanPhase
	plan    scan.Plan
	results []scan.Result
	cursor  int
	done    int // probes finished
	total   int // probes planned
	stats   scan.Stats
	err     string

	cancel context.CancelFunc
	ch     chan scan.Event
}

// scanGeom describes where the results block sits inside the rendered
// panel, so clicks can be mapped back to a result.
type scanGeom struct {
	resStart int // first line of the results block (relative to the panel)
	winStart int // index of the first visible result
}

func newScanPanel() *scanPanel {
	return &scanPanel{phase: scanPhaseIdle}
}

// start cancels a running sweep and begins a new one with the plan
// resolved in a command (network enumeration must not block the UI).
func (s *scanPanel) start(scope scan.Scope) tea.Cmd {
	if scope == "" {
		// First sweep from the input line: the panel has no scope yet,
		// and the local network is what the header line promises.
		scope = scan.ScopeLAN
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.scope = scope
	s.phase = scanPhasePlanning
	s.results = nil
	s.cursor = 0
	s.done, s.total = 0, 0
	s.stats = scan.Stats{}
	s.err = ""
	s.ch = nil
	return func() tea.Msg {
		plan, err := scan.PlanFor(scope)
		return scanPlanMsg{plan: plan, err: err}
	}
}

// readCmd waits for the next event of the given sweep.
func (s *scanPanel) readCmd(ch chan scan.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return scanClosedMsg{ch: ch}
		}
		return scanEventMsg{ch: ch, ev: ev}
	}
}

// update drives the sweep lifecycle: the App forwards these messages to
// the Quick connect screen so the chain keeps running in the background.
func (s *scanPanel) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case scanPlanMsg:
		if m.err != nil {
			s.phase = scanPhaseIdle
			s.err = m.err.Error()
			return a.setStatus(s.err, true), true
		}
		s.plan = m.plan
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel = cancel
		ch := make(chan scan.Event, 512)
		s.ch = ch
		s.phase = scanPhaseRunning
		opt := scan.DefaultOptions()
		go func() {
			scan.Run(ctx, m.plan.Targets, opt, func(ev scan.Event) {
				// Never block the sweep on a slow reader; a cancelled
				// sweep simply stops delivering.
				select {
				case ch <- ev:
				case <-ctx.Done():
				}
			})
			close(ch)
		}()
		return s.readCmd(ch), true

	case scanEventMsg:
		if m.ch != s.ch {
			return nil, true // stale event of an abandoned sweep
		}
		switch m.ev.Kind {
		case scan.EventFound:
			s.results = append(s.results, m.ev.Result)
			scan.Sort(s.results)
		case scan.EventProgress:
			s.done, s.total = m.ev.Done, m.ev.Total
		case scan.EventDone:
			s.stats = m.ev.Stats
			s.done, s.total = m.ev.Stats.Probes, m.ev.Stats.Probes
		}
		if s.phase == scanPhaseRunning {
			return s.readCmd(m.ch), true
		}
		return nil, true

	case scanClosedMsg:
		if m.ch != s.ch {
			return nil, true
		}
		s.phase = scanPhaseDone
		return nil, true
	}
	return nil, false
}

func (s *scanPanel) selected() (scan.Result, bool) {
	if s.cursor >= 0 && s.cursor < len(s.results) {
		return s.results[s.cursor], true
	}
	return scan.Result{}, false
}

// addSelected stores the highlighted SSH service in the inventory.
func (s *scanPanel) addSelected(a *App) tea.Cmd {
	r, ok := s.selected()
	if !ok {
		return nil
	}
	store, err := host.Load()
	if err != nil {
		return a.setStatus(err.Error(), true)
	}
	name := host.AutoName(r.IP)
	if ex := store.Find(name); ex != nil {
		if ex.Hostname == r.IP && ex.Port == r.Port {
			return a.setStatus(name+" is already in the inventory", false)
		}
		// The auto name belongs to another host: keep both.
		for i := 2; ; i++ {
			cand := name + "-" + itoa(i)
			if store.Find(cand) == nil {
				name = cand
				break
			}
		}
	}
	h := host.Normalize(host.Host{Name: name, Hostname: r.IP, Port: r.Port})
	if err := store.Upsert(h); err != nil {
		return a.setStatus(err.Error(), true)
	}
	return a.setStatus("added "+name+" ("+r.Target()+") to the inventory", false)
}

// render paints the panel into height lines and reports where the results
// block starts (and which result is the first visible one).
func (s *scanPanel) render(height int) (string, scanGeom) {
	var g scanGeom

	scope := "local network"
	if s.scope == scan.ScopeAll {
		scope = "every interface"
	}
	head := []string{styleDim.Render("scope: ") + styleKey.Render(scope)}
	if len(s.plan.Nets) > 0 {
		head[0] += styleDim.Render("  ·  " + strings.Join(s.plan.Nets, ", "))
	}
	// What is being probed, on the same line of thought as the scope:
	// when a device is not found, the first question is which network
	// and which ports were actually swept.
	head = append(head, styleDim.Render("ports: ")+styleKey.Render(scan.PortsList()))
	for _, n := range s.plan.Notes {
		head = append(head, styleDim.Render("note: "+n))
	}

	switch s.phase {
	case scanPhaseIdle:
		if s.err != "" {
			head = append(head, styleErr.Render("✗ "+s.err))
		}
		head = append(head, styleDim.Render("press ctrl+r to scan — tab here, then r"))

	case scanPhasePlanning:
		head = append(head, styleDim.Render("resolving local networks…"))

	case scanPhaseRunning:
		line := styleOK.Render("● scanning") + styleDim.Render(
			"  "+itoa(s.done)+"/"+itoa(s.total)+" probes, "+plural(len(s.results), "hit"))
		if s.total > 0 {
			line += styleDim.Render("  (" + itoa(100*s.done/s.total) + "%)")
		}
		head = append(head, line)

	case scanPhaseDone:
		head = append(head, styleOK.Render("✓ done")+styleDim.Render(
			"  "+itoa(s.stats.Probes)+" probes in "+s.stats.Elapsed.Round(time.Millisecond).String()+
				", "+plural(s.stats.Found, "SSH service")))
	}
	head = append(head, "")

	g.resStart = len(head)
	avail := height - g.resStart

	if len(s.results) == 0 {
		if s.phase == scanPhaseDone {
			head = append(head, styleDim.Render(
				"no SSH services found — ctrl+t sweeps every interface, ctrl+r retries"))
		}
		return clipLines(head, height), g
	}
	if avail < 1 {
		return clipLines(head, height), g
	}
	// Window the results so the cursor stays visible in a small panel.
	start := 0
	if s.cursor >= avail {
		start = s.cursor - avail + 1
	}
	g.winStart = start
	for i := start; i < len(s.results) && i < start+avail; i++ {
		r := s.results[i]
		cursor := "  "
		if i == s.cursor {
			cursor = styleSelected.Render("❯ ")
		}
		head = append(head, cursor+
			styleKey.Render(padRight(r.Target(), 22))+
			styleValue.Render(padRight(r.Server(), 30))+
			styleDim.Render(r.Latency.Round(time.Millisecond).String()))
	}
	return clipLines(head, height), g
}

// clipLines joins at most height lines (never slices without a check).
func clipLines(lines []string, height int) string {
	if height < 1 {
		return ""
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}
