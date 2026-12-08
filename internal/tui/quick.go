package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/scan"
	"nssh/internal/ssh"
)

// quickDoneMsg reports an interactive quick session result.
type quickDoneMsg struct {
	raw string
	err error
}

// quickFocus says which half of the screen owns the keys: the input line
// or the embedded network scan panel (tab moves between them).
type quickFocus int

const (
	quickInput quickFocus = iota
	quickScan
)

// quickScreen is quick connect with the network scan embedded below it:
// type any target, or tab into the panel and sweep the LAN for hosts.
type quickScreen struct {
	input     textinput.Model
	lastRaw   string
	offerSave *host.Host
	panel     scanPanel
	focus     quickFocus
}

// quickInputPrompt is the display width of the input prompt ("❯ ").
const quickInputPrompt = 2

func newQuickScreen() *quickScreen {
	ti := textinput.New()
	ti.Placeholder = "deploy@10.0.0.5:22 -i ~/.ssh/key -p 2222"
	ti.Prompt = "❯ "
	ti.Focus()
	return &quickScreen{input: ti}
}

func (s *quickScreen) title() string { return "Quick connect" }

func (s *quickScreen) onShow(a *App) tea.Cmd {
	s.offerSave = nil
	// A scan.Scope payload (the hidden whole-network shortcut) opens the
	// scan panel and starts that sweep; a string payload prefills the
	// input; without one the previous state stays as it was.
	if scope, ok := a.payload.(scan.Scope); ok && scope != "" {
		s.focus = quickScan
		if s.panel.scope != scope || s.panel.phase != scanPhaseRunning {
			return s.panel.start(scope)
		}
		return nil
	}
	if t, ok := a.payload.(string); ok && t != "" {
		s.input.SetValue(t)
		s.input.CursorEnd()
	}
	s.focus = quickInput
	s.input.Focus()
	return textinput.Blink
}

func (s *quickScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case scanPlanMsg, scanEventMsg, scanClosedMsg:
		// The App forwards sweep events here even while another screen is
		// open, so the chain never stalls.
		return s.panel.update(a, m)

	case quickDoneMsg:
		if m.err != nil {
			return a.setStatus(fmt.Sprintf("session ended: %v", m.err), true), true
		}
		// Offer saving an unknown target to the inventory.
		if t, err := ssh.ParseTarget(m.raw); err == nil {
			store, err := host.Load()
			if err == nil && store.Find(m.raw) == nil && store.Find(t.Host) == nil {
				h := host.Normalize(host.Host{
					Name:      host.AutoName(t.Host),
					Hostname:  t.Host,
					User:      t.User,
					Port:      t.Port,
					Identity:  t.Identity,
					ProxyJump: t.Jump,
				})
				s.offerSave = &h
				return a.setStatus("press s to save "+t.Host+" to the inventory", false), true
			}
		}
		return a.setStatus("session closed", false), true

	case tea.KeyMsg:
		if s.focus == quickScan {
			return s.scanKeys(a, m)
		}
		switch m.String() {
		case "tab":
			return s.focusScan(), true
		case "esc":
			return nil, false // global: back to the previous screen
		case "enter":
			raw := strings.TrimSpace(s.input.Value())
			if raw == "" {
				return a.setStatus("type a target first: user@host[:port]", true), true
			}
			if _, err := ssh.ParseTarget(raw); err != nil {
				return a.setStatus(err.Error(), true), true
			}
			s.lastRaw = raw
			s.offerSave = nil
			cmd, spec, err := ops.ShellCommand(raw)
			if err != nil {
				return a.setStatus(err.Error(), true), true
			}
			start := time.Now()
			return tea.ExecProcess(cmd, func(runErr error) tea.Msg {
				ops.RecordShell(spec, start, runErr)
				return quickDoneMsg{raw: raw, err: runErr}
			}), true
		case "s":
			if s.offerSave != nil {
				h := *s.offerSave
				s.offerSave = nil
				return nav(screenForm, formTarget{prefill: &h}), true
			}
		}
		var cmd tea.Cmd
		s.input, cmd = s.input.Update(msg)
		return cmd, true
	}
	return nil, false
}

// scanKeys handles the keys while the scan panel has focus.
func (s *quickScreen) scanKeys(a *App, m tea.KeyMsg) (tea.Cmd, bool) {
	switch m.String() {
	case "esc":
		return nil, false // global: back to the previous screen
	case "tab":
		return s.focusInput(), true
	case "up", "k":
		if s.panel.cursor > 0 {
			s.panel.cursor--
		}
		return nil, true
	case "down", "j":
		if s.panel.cursor < len(s.panel.results)-1 {
			s.panel.cursor++
		}
		return nil, true
	case "enter":
		if r, ok := s.panel.selected(); ok {
			return s.useTarget(r.Target()), true
		}
		return nil, true
	case "a":
		return s.panel.addSelected(a), true
	case "r":
		return s.panel.start(s.panel.scope), true
	case "t":
		other := scan.ScopeAll
		if s.panel.scope == scan.ScopeAll {
			other = scan.ScopeLAN
		}
		return s.panel.start(other), true
	}
	return nil, false
}

// focusScan moves the keys to the scan panel, starting a LAN sweep when
// nothing has run yet.
func (s *quickScreen) focusScan() tea.Cmd {
	s.focus = quickScan
	s.input.Blur()
	if s.panel.phase == scanPhaseIdle {
		return s.panel.start(scan.ScopeLAN)
	}
	return nil
}

// focusInput moves the keys back to the target line.
func (s *quickScreen) focusInput() tea.Cmd {
	s.focus = quickInput
	s.input.Focus()
	return textinput.Blink
}

// useTarget puts a scan hit into the input line and returns the keys to it.
func (s *quickScreen) useTarget(target string) tea.Cmd {
	s.input.SetValue(target)
	s.input.CursorEnd()
	return s.focusInput()
}

// panelTop is the body line on which the scan panel starts: description,
// blank, input, blank — plus the two lines of the save-to-inventory hint
// while it is offered.
func (s *quickScreen) panelTop() int {
	top := 4
	if s.offerSave != nil {
		top += 2
	}
	return top
}

func (s *quickScreen) view(a *App) string {
	bodyH := a.bodyHeight()
	lines := []string{
		styleDim.Render("Connect to any address — it does not need to be in your inventory."),
		"",
		s.input.View(),
	}
	if s.offerSave != nil {
		lines = append(lines, "",
			styleOK.Render("✓ session ok")+styleDim.Render(" — press ")+
				styleKey.Render("s")+styleDim.Render(" to save this host to the inventory"))
	}
	lines = append(lines, "")
	if panelH := bodyH - len(lines); panelH > 0 {
		text, _ := s.panel.render(panelH)
		lines = append(lines, strings.Split(text, "\n")...)
	}
	return strings.Join(lines, "\n")
}

// onMouse maps a click: the input block focuses (and positions) the text
// cursor, the results block selects a host — a second click on the same
// row puts it into the input line.
func (s *quickScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	row := m.Y - 2 // body row: the header occupies the first two lines
	if row < 0 {
		return nil, false
	}
	if top := s.panelTop(); row < top {
		s.focus = quickInput
		s.input.Focus()
		s.input.SetCursor(clickOffset(m.X, quickInputPrompt, s.input.Value()))
		return textinput.Blink, true
	}
	panelH := a.bodyHeight() - s.panelTop()
	_, geom := s.panel.render(panelH)
	panelRow := row - s.panelTop()
	if len(s.panel.results) == 0 || panelRow < geom.resStart {
		return nil, false
	}
	idx := geom.winStart + panelRow - geom.resStart
	if idx < 0 || idx >= len(s.panel.results) {
		return nil, false
	}
	s.panel.cursor = idx
	if a.clickRow(row) {
		return s.useTarget(s.panel.results[idx].Target()), true
	}
	return nil, true
}

// clickOffset converts a click column into a text cursor position.
func clickOffset(x, promptWidth int, value string) int {
	pos := x - promptWidth
	if pos < 0 {
		return 0
	}
	if n := len([]rune(value)); pos > n {
		return n
	}
	return pos
}

func (s *quickScreen) helpLines() [][2]string {
	if s.focus == quickScan {
		return [][2]string{
			{"tab", "back to the input line"},
			{"↑/↓", "select a found host"},
			{"enter", "use it in the input line"},
			{"a", "add to inventory"},
			{"r", "rescan"},
			{"t", "toggle scope (lan / all)"},
			{"esc", "back"},
		}
	}
	return [][2]string{
		{"enter", "connect to the typed target"},
		{"tab", "network scan panel"},
		{"s", "save the last target to inventory"},
		{"esc", "back"},
	}
}
