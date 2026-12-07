package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/ssh"
)

// quickDoneMsg reports an interactive quick session result.
type quickDoneMsg struct {
	raw string
	err error
}

type quickScreen struct {
	input     textinput.Model
	lastRaw   string
	offerSave *host.Host
}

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
	// A payload (e.g. a target picked on the scan screen) prefills the
	// input; without one the previous text stays as it was.
	if t, ok := a.payload.(string); ok && t != "" {
		s.input.SetValue(t)
		s.input.CursorEnd()
	}
	s.input.Focus()
	return textinput.Blink
}

func (s *quickScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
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
		switch m.String() {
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

func (s *quickScreen) view(a *App) string {
	var b strings.Builder
	b.WriteString(styleDim.Render("Connect to any address — it does not need to be in your inventory.") + "\n\n")
	b.WriteString(s.input.View() + "\n")
	if s.offerSave != nil {
		b.WriteString("\n" + styleOK.Render("✓ session ok") + styleDim.Render(" — press ") +
			styleKey.Render("s") + styleDim.Render(" to save this host to the inventory"))
	}
	b.WriteString("\n" + styleDim.Render("enter=connect  esc=back"))
	return b.String()
}

func (s *quickScreen) helpLines() [][2]string {
	return [][2]string{
		{"enter", "connect to the typed target"},
		{"s", "save the last target to inventory"},
		{"esc", "back"},
	}
}
