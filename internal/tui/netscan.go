package tui

import (
	"context"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/scan"
)

// scanPhase is the lifecycle of one sweep on the scan screen.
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

// scanScreen shows a live sweep of the local network for SSH services.
type scanScreen struct {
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

func newScanScreen() *scanScreen {
	return &scanScreen{phase: scanPhaseIdle}
}

func (s *scanScreen) title() string {
	switch s.phase {
	case scanPhasePlanning:
		return "Scan · planning"
	case scanPhaseRunning:
		return "Scan · scanning"
	case scanPhaseDone:
		return "Scan · done"
	}
	return "Network scan"
}

// onShow starts a sweep when the caller asked for one (the payload is a
// scan.Scope) or when nothing has run yet; otherwise the previous
// results stay on screen.
func (s *scanScreen) onShow(a *App) tea.Cmd {
	if sc, ok := a.payload.(scan.Scope); ok && sc != "" {
		if s.scope != sc || s.phase != scanPhaseRunning {
			return s.start(sc)
		}
		return nil
	}
	if s.phase == scanPhaseIdle {
		return s.start(scan.ScopeLAN)
	}
	return nil
}

// start cancels a running sweep and begins a new one with the plan
// resolved in a command (network enumeration must not block the UI).
func (s *scanScreen) start(scope scan.Scope) tea.Cmd {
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
func (s *scanScreen) readCmd(ch chan scan.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return scanClosedMsg{ch: ch}
		}
		return scanEventMsg{ch: ch, ev: ev}
	}
}

func (s *scanScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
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

	case tea.KeyMsg:
		switch m.String() {
		case "esc":
			// Leaving the screen stops the sweep; the global layer
			// performs the actual navigation.
			if s.phase == scanPhaseRunning && s.cancel != nil {
				s.cancel()
			}
			return nil, false
		case "up", "k":
			if s.cursor > 0 {
				s.cursor--
			}
			return nil, true
		case "down", "j":
			if s.cursor < len(s.results)-1 {
				s.cursor++
			}
			return nil, true
		case "enter":
			if r, ok := s.selected(); ok {
				return nav(screenQuick, r.Target()), true
			}
			return nil, true
		case "a":
			return s.addSelected(a), true
		case "r":
			return s.start(s.scope), true
		case "t":
			other := scan.ScopeAll
			if s.scope == scan.ScopeAll {
				other = scan.ScopeLAN
			}
			return s.start(other), true
		}
		return nil, false
	}
	return nil, false
}

func (s *scanScreen) selected() (scan.Result, bool) {
	if s.cursor >= 0 && s.cursor < len(s.results) {
		return s.results[s.cursor], true
	}
	return scan.Result{}, false
}

// addSelected stores the highlighted SSH service in the inventory.
func (s *scanScreen) addSelected(a *App) tea.Cmd {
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

func (s *scanScreen) view(a *App) string {
	var b strings.Builder

	scope := "local network"
	if s.scope == scan.ScopeAll {
		scope = "every interface"
	}
	head := styleDim.Render("scope: ") + styleKey.Render(scope)
	if len(s.plan.Nets) > 0 {
		head += styleDim.Render("  ·  " + strings.Join(s.plan.Nets, ", "))
	}
	b.WriteString(head + "\n")
	for _, n := range s.plan.Notes {
		b.WriteString(styleDim.Render("note: "+n) + "\n")
	}

	switch s.phase {
	case scanPhaseIdle:
		if s.err != "" {
			b.WriteString(styleErr.Render("✗ "+s.err) + "\n")
		}
		b.WriteString(styleDim.Render("press r to scan"))

	case scanPhasePlanning:
		b.WriteString(styleDim.Render("resolving local networks…"))

	case scanPhaseRunning:
		line := styleOK.Render("● scanning") + styleDim.Render(
			"  "+itoa(s.done)+"/"+itoa(s.total)+" probes, "+plural(len(s.results), "hit"))
		if s.total > 0 {
			line += styleDim.Render("  (" + itoa(100*s.done/s.total) + "%)")
		}
		b.WriteString(line)

	case scanPhaseDone:
		line := styleOK.Render("✓ done") + styleDim.Render(
			"  "+itoa(s.stats.Probes)+" probes in "+s.stats.Elapsed.Round(time.Millisecond).String()+
				", "+plural(s.stats.Found, "SSH service"))
		b.WriteString(line)
	}

	b.WriteString("\n")
	if len(s.results) == 0 {
		if s.phase == scanPhaseDone {
			b.WriteString("\n" + styleDim.Render("no SSH services found — press t to scan every interface, r to retry"))
		}
		return b.String()
	}
	b.WriteString("\n")
	for i, r := range s.results {
		cursor := "  "
		if i == s.cursor {
			cursor = styleSelected.Render("❯ ")
		}
		b.WriteString(cursor +
			styleKey.Render(padRight(r.Target(), 22)) +
			styleValue.Render(padRight(r.Server(), 30)) +
			styleDim.Render(r.Latency.Round(time.Millisecond).String()) + "\n")
	}
	return b.String()
}

func (s *scanScreen) helpLines() [][2]string {
	return [][2]string{
		{"↑/↓", "select host"},
		{"enter", "quick-connect to it"},
		{"a", "add to inventory"},
		{"r", "rescan"},
		{"t", "toggle scope (lan / all)"},
		{"esc", "back"},
	}
}
