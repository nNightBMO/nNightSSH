package tui

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/textutil"
)

type detailScreen struct {
	name string
	h    *host.Host
	err  string
}

func (s *detailScreen) title() string { return "Host detail" }

func (s *detailScreen) onShow(a *App) tea.Cmd {
	name, _ := a.payload.(string)
	s.name = name
	return func() tea.Msg {
		store, err := host.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		h := store.Find(name)
		if h == nil {
			return statusMsg{text: fmt.Sprintf("host %q not found — run: nssh list", name), err: true}
		}
		return detailLoadedMsg{h: *h}
	}
}

type detailLoadedMsg struct{ h host.Host }

func (s *detailScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case detailLoadedMsg:
		s.h = &m.h
		return nil, true
	case tea.KeyMsg:
		if s.h == nil {
			return nil, false
		}
		switch m.String() {
		case "enter":
			return a.connectInApp(s.h.Name), true
		case "e":
			return nav(screenForm, formTarget{name: s.h.Name}), true
		case "d":
			return tea.Batch(
				func() tea.Msg {
					store, err := host.Load()
					if err != nil {
						return statusMsg{text: err.Error(), err: true}
					}
					if err := store.Remove(s.h.Name); err != nil {
						return statusMsg{text: err.Error(), err: true}
					}
					return statusMsg{text: "deleted " + s.h.Name, err: false}
				},
				navBack(),
			), true
		case "c":
			copyOSC52(s.h.Address())
			return a.setStatus("copied "+s.h.Address()+" to clipboard", false), true
		case "s":
			// "s" re-runs the status probe for this host.
			return func() tea.Msg {
				ok, latency, err := ops.Check(s.h.Name, 5*time.Second)
				if err != nil {
					return statusMsg{text: err.Error(), err: true}
				}
				if !ok {
					return statusMsg{text: s.h.Name + " unreachable", err: true}
				}
				return statusMsg{text: fmt.Sprintf("%s up (%s)", s.h.Name, textutil.Duration(latency)), err: false}
			}, true
		}
	}
	return nil, false
}

func (s *detailScreen) view(a *App) string {
	if s.h == nil {
		return styleDim.Render("loading…")
	}
	h := s.h
	rows := [][2]string{
		{"name", h.Name},
		{"address", h.Address()},
		{"user", orDash(h.User)},
		{"port", itoa(h.Port)},
		{"identity", orDash(h.Identity)},
		{"proxy jump", orDash(h.ProxyJump)},
		{"tags", orDash(strings.Join(h.Tags, ", "))},
		{"description", orDash(h.Description)},
		{"on connect", orDash(strings.Join(h.OnConnect, " ; "))},
	}
	labelW := 0
	for _, r := range rows {
		if len(r[0]) > labelW {
			labelW = len(r[0])
		}
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(styleDim.Render(padRight(r[0], labelW)) + "  " + styleValue.Render(r[1]) + "\n")
	}
	if len(h.Forwards) > 0 {
		b.WriteString("\n" + styleDim.Render("forwards:") + "\n")
		for _, f := range h.Forwards {
			b.WriteString("  " + fmt.Sprintf("%s %s → %s\n", f.Type, f.Listen, f.Target))
		}
	}
	b.WriteString("\n" + styleDim.Render("enter=connect  e=edit  d=delete  c=copy address  s=status"))
	return b.String()
}

func (s *detailScreen) helpLines() [][2]string {
	return [][2]string{
		{"enter", "connect"},
		{"e", "edit host"},
		{"d", "delete host"},
		{"c", "copy address (OSC52)"},
		{"s", "check status"},
		{"esc", "back"},
	}
}

func orDash(s string) string {
	if s == "" {
		return styleDim.Render("-")
	}
	return s
}

// copyOSC52 writes the value to the terminal clipboard via OSC52, which
// most modern terminals (and tmux) understand.
func copyOSC52(v string) {
	enc := base64.StdEncoding.EncodeToString([]byte(v))
	fmt.Printf("\x1b]52;c;%s\x07", enc)
}
