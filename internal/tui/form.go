package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/config"
	"nssh/internal/host"
)

type formField struct {
	label string
	key   string
	input textinput.Model
}

type formScreen struct {
	fields []formField
	idx    int
	target formTarget
	width  int
	err    string
}

func (s *formScreen) title() string {
	if s.target.name != "" {
		return "Edit host"
	}
	return "New host"
}

func (s *formScreen) onShow(a *App) tea.Cmd {
	t, _ := a.payload.(formTarget)
	s.target = t
	s.idx = 0
	s.err = ""
	s.fields = nil

	defs := []struct{ label, key, val string }{
		{"Name (alias)", "name", ""},
		{"Hostname / IP", "hostname", ""},
		{"User", "user", ""},
		{"Port", "port", "22"},
		{"Identity file", "identity", ""},
		{"ProxyJump (inventory name)", "jump", ""},
		{"Tags (comma-separated)", "tags", ""},
		{"Description", "desc", ""},
	}
	if t.name != "" {
		store, err := host.Load()
		if err == nil {
			if h := store.Find(t.name); h != nil {
				defs[0].val = h.Name
				defs[1].val = h.Hostname
				defs[2].val = h.User
				defs[3].val = strconv.Itoa(h.Port)
				defs[4].val = h.Identity
				defs[5].val = h.ProxyJump
				defs[6].val = strings.Join(h.Tags, ",")
				defs[7].val = h.Description
			}
		}
	} else if t.prefill != nil {
		h := t.prefill
		defs[0].val = h.Name
		defs[1].val = h.Hostname
		defs[2].val = h.User
		if h.Port != 0 {
			defs[3].val = strconv.Itoa(h.Port)
		}
		defs[4].val = h.Identity
		defs[5].val = h.ProxyJump
		defs[6].val = strings.Join(h.Tags, ",")
		defs[7].val = h.Description
	}
	for i, d := range defs {
		ti := textinput.New()
		ti.SetValue(d.val)
		ti.Prompt = ""
		ti.CharLimit = 256
		if i == 0 {
			ti.Focus()
		}
		s.fields = append(s.fields, formField{label: d.label, key: d.key, input: ti})
	}
	return textinput.Blink
}

func (s *formScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tea.KeyMsg:
		switch m.String() {
		case "tab", "down":
			return s.focus(a, s.idx+1), true
		case "shift+tab", "up":
			return s.focus(a, s.idx-1), true
		case "enter":
			if s.idx == len(s.fields)-1 {
				return s.save(a), true
			}
			return s.focus(a, s.idx+1), true
		case "ctrl+s":
			return s.save(a), true
		case "esc":
			return nil, false // global back
		}
		var cmd tea.Cmd
		s.fields[s.idx].input, cmd = s.fields[s.idx].input.Update(msg)
		return cmd, true
	}
	return nil, false
}

// onMouse focuses the field under the cursor and puts the caret at the
// clicked column (the field rows start below the title and the blank line,
// each line is "❯ " + label + two spaces + the input).
func (s *formScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	if len(s.fields) == 0 {
		return nil, false
	}
	idx := bodyRow(m) - 2
	if idx < 0 || idx >= len(s.fields) {
		return nil, false
	}
	labelW := 0
	for _, f := range s.fields {
		if len(f.label) > labelW {
			labelW = len(f.label)
		}
	}
	cmd := s.focus(a, idx)
	s.fields[idx].input.SetCursor(clickOffset(m.X, 2+labelW+2, s.fields[idx].input.Value()))
	return cmd, true
}

func (s *formScreen) focus(a *App, idx int) tea.Cmd {
	if idx < 0 {
		idx = 0
	}
	if idx >= len(s.fields) {
		idx = len(s.fields) - 1
	}
	s.fields[s.idx].input.Blur()
	s.idx = idx
	s.fields[s.idx].input.Focus()
	return textinput.Blink
}

func (s *formScreen) value(key string) string {
	for _, f := range s.fields {
		if f.key == key {
			return strings.TrimSpace(f.input.Value())
		}
	}
	return ""
}

func (s *formScreen) save(a *App) tea.Cmd {
	h := host.Host{
		Name:        s.value("name"),
		Hostname:    s.value("hostname"),
		User:        s.value("user"),
		Identity:    s.value("identity"),
		ProxyJump:   s.value("jump"),
		Description: s.value("desc"),
	}
	if p := s.value("port"); p != "" {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return a.setStatus("invalid port "+p+" — enter 1-65535", true)
		}
		h.Port = port
	}
	for _, t := range strings.Split(s.value("tags"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			h.Tags = append(h.Tags, t)
		}
	}
	if h.Hostname == "" {
		return a.setStatus("hostname is required", true)
	}
	if h.Name == "" {
		h.Name = host.AutoName(h.Hostname)
	}
	h = host.Normalize(h)

	return func() tea.Msg {
		cfg, _ := config.Load() // defaults for empty user
		if cfg != nil && h.User == "" {
			h.User = cfg.Defaults.User
		}
		store, err := host.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		if s.target.name == "" && store.Find(h.Name) != nil {
			return statusMsg{text: fmt.Sprintf("host %q already exists — pick another name", h.Name), err: true}
		}
		if err := store.Upsert(h); err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		return formSavedMsg{name: h.Name}
	}
}

// formSavedMsg returns to the previous screen with a confirmation.
type formSavedMsg struct{ name string }

func (s *formScreen) view(a *App) string {
	var b strings.Builder
	if s.target.name != "" {
		b.WriteString(styleDim.Render("Editing "+s.target.name) + "\n\n")
	} else if s.target.prefill != nil {
		b.WriteString(styleDim.Render("Saving quick-connect target to inventory") + "\n\n")
	} else {
		b.WriteString(styleDim.Render("New host — tab/enter to advance, ctrl+s to save") + "\n\n")
	}
	labelW := 0
	for _, f := range s.fields {
		if len(f.label) > labelW {
			labelW = len(f.label)
		}
	}
	for i, f := range s.fields {
		cursor := "  "
		label := styleDim.Render(padRight(f.label, labelW))
		if i == s.idx {
			cursor = styleSelected.Render("❯ ")
			label = styleSelected.Render(padRight(f.label, labelW))
		}
		b.WriteString(cursor + label + "  " + f.input.View() + "\n")
	}
	if s.err != "" {
		b.WriteString("\n" + styleErr.Render(s.err))
	}
	b.WriteString("\n" + styleDim.Render("tab/↑↓=move  enter=next  ctrl+s=save  esc=cancel"))
	return b.String()
}

func (s *formScreen) helpLines() [][2]string {
	return [][2]string{
		{"tab/shift+tab", "move between fields"},
		{"enter", "next field / save"},
		{"ctrl+s", "save"},
		{"esc", "cancel"},
	}
}
