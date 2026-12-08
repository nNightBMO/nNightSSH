package tui

import (
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/history"
	"nssh/internal/textutil"
)

type histItem struct{ e history.Entry }

func (i histItem) Title() string {
	status := styleOK.Render("✓")
	if i.e.Status != history.StatusOK {
		status = styleErr.Render("✗")
	}
	return status + " " + i.e.Target
}

func (i histItem) Description() string {
	when := textutil.RelativeTime(i.e.StartedAt)
	dur := textutil.Duration(time.Duration(i.e.DurationMS) * time.Millisecond)
	cmd := i.e.Command
	if cmd == "" {
		cmd = "interactive"
	}
	return styleDim.Render(when+" · "+i.e.Kind+" · "+dur) + "  " + styleValue.Render(cmd)
}

func (i histItem) FilterValue() string {
	return i.e.Host + " " + i.e.Target + " " + i.e.Command + " " + i.e.Kind
}

type historyScreen struct {
	list          list.Model
	confirmClear  bool
	confirmDelete string
	loaded        bool
}

func newHistoryScreen() *historyScreen {
	l := list.New(nil, list.NewDefaultDelegate(), 80, 20)
	l.SetShowHelp(false) // the app footer is the single key-help source
	return &historyScreen{list: l}
}

func (s *historyScreen) title() string { return "History" }

func (s *historyScreen) onShow(a *App) tea.Cmd {
	return func() tea.Msg {
		st, err := history.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		entries := st.Search("", 100)
		items := make([]list.Item, 0, len(entries))
		for _, e := range entries {
			items = append(items, histItem{e: e})
		}
		return historyLoadedMsg{items: items}
	}
}

type historyLoadedMsg struct{ items []list.Item }

func (s *historyScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.list.SetSize(m.Width-2, a.bodyHeight()-1)
		return nil, true
	case historyLoadedMsg:
		s.list.SetItems(m.items)
		s.loaded = true
		return nil, true
	case tea.KeyMsg:
		if s.list.FilterState() == list.Filtering {
			var cmd tea.Cmd
			s.list, cmd = s.list.Update(m)
			return cmd, true
		}
		// esc/q/? belong to the global layer (back / quit / help).
		if globalListKey(&s.list, m) {
			return nil, false
		}
		switch m.String() {
		case "enter":
			if it, ok := s.list.SelectedItem().(histItem); ok {
				target := it.e.Host
				if target == "" {
					target = it.e.Target
				}
				return a.connectInApp(target), true
			}
			return nil, true
		case "d":
			it, ok := s.list.SelectedItem().(histItem)
			if !ok {
				return nil, true
			}
			if s.confirmDelete == it.e.ID {
				s.confirmDelete = ""
				return tea.Batch(s.deleteEntry(it.e.ID), s.onShow(a),
					a.setStatus("history entry deleted", false)), true
			}
			s.confirmDelete = it.e.ID
			return a.setStatus("press d again to delete this entry", true), true
		case "x":
			if s.confirmClear {
				s.confirmClear = false
				return tea.Batch(func() tea.Msg {
					st, err := history.Load()
					if err != nil {
						return statusMsg{text: err.Error(), err: true}
					}
					if err := st.Clear(); err != nil {
						return statusMsg{text: err.Error(), err: true}
					}
					return statusMsg{text: "history cleared", err: false}
				}, s.onShow(a)), true
			}
			s.confirmClear = true
			return a.setStatus("press x again to wipe the whole history", true), true
		default:
			var cmd tea.Cmd
			s.list, cmd = s.list.Update(m)
			return cmd, true
		}
	}
	var cmd tea.Cmd
	s.list, cmd = s.list.Update(msg)
	return cmd, true
}

// onMouse selects the entry under the cursor; a double click reconnects
// to it (the same action as enter).
func (s *historyScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	hit, double := listClick(&s.list, a, m)
	if !hit {
		return nil, false
	}
	if double {
		if it, ok := s.list.SelectedItem().(histItem); ok {
			target := it.e.Host
			if target == "" {
				target = it.e.Target
			}
			return a.connectInApp(target), true
		}
	}
	return nil, true
}

func (s *historyScreen) deleteEntry(id string) tea.Cmd {
	return func() tea.Msg {
		st, err := history.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		for i, e := range st.Entries {
			if e.ID == id {
				st.Entries = append(st.Entries[:i], st.Entries[i+1:]...)
				break
			}
		}
		if err := st.Save(); err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		return nil
	}
}

func (s *historyScreen) view(a *App) string {
	if !s.loaded && len(s.list.Items()) == 0 {
		return styleDim.Render("loading history…")
	}
	if len(s.list.Items()) == 0 {
		return "\n  " + styleDim.Render("no history yet — connect once: press enter on a host") + "\n"
	}
	v := s.list.View()
	if s.confirmClear {
		v += "\n" + styleErr.Render("press x again to wipe the whole history")
	} else if s.confirmDelete != "" {
		v += "\n" + styleErr.Render("press d again to delete this entry")
	}
	return v
}

func (s *historyScreen) helpLines() [][2]string {
	return [][2]string{
		{"/", "filter"},
		{"enter", "reconnect"},
		{"d", "delete entry"},
		{"x", "clear history"},
		{"esc", "back"},
	}
}
