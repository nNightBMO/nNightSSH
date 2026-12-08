package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/ops"
)

// hostStatusMsg carries an async reachability probe result.
type hostStatusMsg struct {
	name string
	up   bool
}

// hostItem adapts a host to the bubbles list.
type hostItem struct {
	h      host.Host
	status int // 0 unknown, 1 up, -1 down
}

func (i hostItem) Title() string {
	symbol := "  "
	switch i.status {
	case 1:
		symbol = styleOK.Render("● ") + " "
	case -1:
		symbol = styleDim.Render("○ ") + " "
	default:
		symbol = styleDim.Render("· ") + " "
	}
	return symbol + i.h.Name
}

func (i hostItem) Description() string {
	parts := []string{styleValue.Render(i.h.Address())}
	if len(i.h.Tags) > 0 {
		parts = append(parts, styleDim.Render("["+strings.Join(i.h.Tags, ",")+"]"))
	}
	if i.h.ProxyJump != "" {
		parts = append(parts, styleDim.Render("via "+i.h.ProxyJump))
	}
	if i.h.Description != "" {
		parts = append(parts, styleDim.Render(i.h.Description))
	}
	return strings.Join(parts, " ")
}

func (i hostItem) FilterValue() string {
	return i.h.Name + " " + i.h.Hostname + " " + i.h.User + " " + strings.Join(i.h.Tags, " ")
}

type hostsScreen struct {
	list          list.Model
	confirmDelete string
	loaded        bool
}

func newHostsScreen() *hostsScreen {
	l := list.New(nil, list.NewDefaultDelegate(), 80, 20)
	l.SetShowHelp(false) // the app footer is the single key-help source
	return &hostsScreen{list: l}
}

func (s *hostsScreen) title() string { return "Hosts" }

func (s *hostsScreen) onShow(a *App) tea.Cmd {
	return tea.Batch(s.reload(a), s.probeAll())
}

func (s *hostsScreen) reload(a *App) tea.Cmd {
	return func() tea.Msg {
		store, err := host.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		items := make([]list.Item, 0, len(store.Hosts))
		for _, h := range store.Hosts {
			items = append(items, hostItem{h: h})
		}
		return hostsLoadedMsg{items: items}
	}
}

type hostsLoadedMsg struct{ items []list.Item }

// probeAll checks every host in the background; results stream in as
// hostStatusMsg so the list paints progressively.
func (s *hostsScreen) probeAll() tea.Cmd {
	return func() tea.Msg {
		store, err := host.Load()
		if err != nil {
			return nil
		}
		ch := make(chan hostStatusMsg, len(store.Hosts))
		for _, h := range store.Hosts {
			h := h
			go func() {
				ok, _, err := ops.Check(h.Name, 5*time.Second)
				ch <- hostStatusMsg{name: h.Name, up: err == nil && ok}
			}()
		}
		// Bubbletea needs one message per result; forward them one by one
		// through a follow-up command batch.
		var cmds []tea.Cmd
		for range store.Hosts {
			msg := <-ch
			cmds = append(cmds, func() tea.Msg { return msg })
		}
		return tea.Batch(cmds...)
	}
}

func (s *hostsScreen) selected() (hostItem, bool) {
	if it, ok := s.list.SelectedItem().(hostItem); ok {
		return it, true
	}
	return hostItem{}, false
}

func (s *hostsScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.setSize(a, m.Width)
		return nil, true

	case hostsLoadedMsg:
		s.list.SetItems(m.items)
		s.loaded = true
		return nil, true

	case hostStatusMsg:
		for idx, it := range s.list.Items() {
			if hi, ok := it.(hostItem); ok && hi.h.Name == m.name {
				if m.up {
					hi.status = 1
				} else {
					hi.status = -1
				}
				s.list.SetItem(idx, hi)
			}
		}
		return nil, true

	case tea.KeyMsg:
		// While filtering, everything belongs to the list.
		if s.list.FilterState() == list.Filtering {
			var cmd tea.Cmd
			s.list, cmd = s.list.Update(msg)
			return cmd, true
		}
		// esc/q/? belong to the global layer (back / quit / help).
		if globalListKey(&s.list, m) {
			return nil, false
		}
		switch m.String() {
		case "enter":
			if it, ok := s.selected(); ok {
				return nav(screenDetail, it.h.Name), true
			}
			return nil, true
		case "n":
			return nav(screenForm, nil), true
		case "e":
			if it, ok := s.selected(); ok {
				return nav(screenForm, formTarget{name: it.h.Name}), true
			}
			return nil, true
		case "c":
			if it, ok := s.selected(); ok {
				return connectCmd(it.h.Name), true
			}
			return nil, true
		case "d":
			it, ok := s.selected()
			if !ok {
				return nil, true
			}
			if s.confirmDelete == it.h.Name {
				s.confirmDelete = ""
				return tea.Batch(
					s.remove(it.h.Name),
					s.reload(a),
					a.setStatus("deleted "+it.h.Name, false),
				), true
			}
			s.confirmDelete = it.h.Name
			return a.setStatus("press d again to delete "+it.h.Name, true), true
		case "r":
			return s.probeAll(), true
		default:
			var cmd tea.Cmd
			s.list, cmd = s.list.Update(msg)
			return cmd, true
		}
	}
	var cmd tea.Cmd
	s.list, cmd = s.list.Update(msg)
	return cmd, true
}

func (s *hostsScreen) remove(name string) tea.Cmd {
	return func() tea.Msg {
		store, err := host.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		if err := store.Remove(name); err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		return nil
	}
}

func (s *hostsScreen) setSize(a *App, w int) {
	// The list fills the window body (one line of slack), whatever
	// frame chrome the current screen draws around it.
	s.list.SetSize(w-2, a.bodyHeight()-1)
}

// onMouse selects the host under the cursor; a double click opens its
// details (the same action as enter).
func (s *hostsScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	hit, double := listClick(&s.list, a, m)
	if !hit {
		return nil, false
	}
	if double {
		if it, ok := s.selected(); ok {
			return nav(screenDetail, it.h.Name), true
		}
	}
	return nil, true
}

func (s *hostsScreen) view(a *App) string {
	if !s.loaded && len(s.list.Items()) == 0 {
		return styleDim.Render("loading hosts…")
	}
	if len(s.list.Items()) == 0 {
		return "\n  " + styleDim.Render("no hosts yet — press ") +
			styleKey.Render("n") + styleDim.Render(" to add one") + "\n"
	}
	v := s.list.View()
	if s.confirmDelete != "" {
		v += "\n" + styleErr.Render("press d again to confirm deletion of "+s.confirmDelete)
	}
	return v
}

func (s *hostsScreen) helpLines() [][2]string {
	return [][2]string{
		{"/", "filter"},
		{"enter", "details"},
		{"n", "new host"},
		{"e", "edit"},
		{"c", "connect"},
		{"d", "delete"},
		{"r", "recheck status"},
		{"esc", "back"},
	}
}

// formTarget tells the form screen which host to edit ("" = create).
type formTarget struct {
	name    string
	prefill *host.Host // quick-connect "save to inventory" flow
}

// connectCmd opens an interactive session by suspending the TUI
// (tea.ExecProcess): ssh takes the terminal, then the UI is restored.
func connectCmd(request string) tea.Cmd {
	cmd, spec, err := ops.ShellCommand(request)
	if err != nil {
		return func() tea.Msg { return statusMsg{text: err.Error(), err: true} }
	}
	start := time.Now()
	return tea.ExecProcess(cmd, func(runErr error) tea.Msg {
		ops.RecordShell(spec, start, runErr)
		if runErr != nil {
			return statusMsg{text: fmt.Sprintf("session ended: %v", runErr), err: true}
		}
		return statusMsg{text: "session closed", err: false}
	})
}
