package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/snippet"
)

type snipItem struct{ s snippet.Snippet }

func (i snipItem) Title() string { return styleValue.Render(i.s.Name) }

func (i snipItem) Description() string {
	meta := ""
	if len(i.s.Tags) > 0 {
		meta = styleDim.Render("[" + strings.Join(i.s.Tags, ",") + "] ")
	}
	return meta + styleDim.Render(i.s.Command)
}

func (i snipItem) FilterValue() string {
	return i.s.Name + " " + i.s.Command + " " + i.s.Description + " " + strings.Join(i.s.Tags, " ")
}

// Snippet sub-modes: browsing, picking hosts to run on, creating a new
// snippet (name → command) and editing the command of an existing one.
type snipMode int

const (
	snipBrowse snipMode = iota
	snipRun
	snipNewName
	snipNewCmd
	snipEditCmd
)

type snippetsScreen struct {
	list    list.Model
	mode    snipMode
	input   textinput.Model
	pending snippet.Snippet
	loaded  bool
}

func newSnippetsScreen() *snippetsScreen {
	ti := textinput.New()
	ti.Prompt = ""
	ti.CharLimit = 512
	l := list.New(nil, list.NewDefaultDelegate(), 80, 20)
	l.SetShowHelp(false) // the app footer is the single key-help source
	return &snippetsScreen{
		list:  l,
		input: ti,
	}
}

func (s *snippetsScreen) title() string {
	switch s.mode {
	case snipRun:
		return "Snippets · run"
	case snipNewName, snipNewCmd:
		return "Snippets · new"
	case snipEditCmd:
		return "Snippets · edit"
	}
	return "Snippets"
}

func (s *snippetsScreen) onShow(a *App) tea.Cmd {
	if s.mode == snipBrowse {
		return s.load()
	}
	return nil
}

func (s *snippetsScreen) load() tea.Cmd {
	return func() tea.Msg {
		st, err := snippet.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		items := make([]list.Item, 0, len(st.Snippets))
		for _, sn := range st.Snippets {
			items = append(items, snipItem{s: sn})
		}
		return snipsLoadedMsg{items: items}
	}
}

type snipsLoadedMsg struct{ items []list.Item }

func (s *snippetsScreen) selected() (snippet.Snippet, bool) {
	if it, ok := s.list.SelectedItem().(snipItem); ok {
		return it.s, true
	}
	return snippet.Snippet{}, false
}

func (s *snippetsScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.list.SetSize(m.Width-2, a.bodyHeight()-1)
		return nil, true
	case snipsLoadedMsg:
		s.list.SetItems(m.items)
		s.loaded = true
		return nil, true
	case snipSavedMsg:
		s.mode = snipBrowse
		return tea.Batch(s.load(), a.setStatus("saved snippet "+m.name, false)), true

	case tea.KeyMsg:
		// Input modes capture everything.
		if s.mode != snipBrowse {
			switch m.String() {
			case "esc":
				s.mode = snipBrowse
				s.input.Blur()
				return a.setStatus("cancelled", false), true
			case "enter":
				return s.submit(a), true
			}
			var cmd tea.Cmd
			s.input, cmd = s.input.Update(m)
			return cmd, true
		}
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
		case "enter", "r":
			sn, ok := s.selected()
			if !ok {
				return nil, true
			}
			s.mode = snipRun
			s.input.SetValue("")
			s.input.Placeholder = "host names (space-separated) or 'all'"
			s.input.Focus()
			s.pending = sn
			return textinput.Blink, true
		case "n":
			s.mode = snipNewName
			s.pending = snippet.Snippet{}
			s.input.SetValue("")
			s.input.Placeholder = "snippet name (A-Za-z0-9._-)"
			s.input.Focus()
			return textinput.Blink, true
		case "e":
			sn, ok := s.selected()
			if !ok {
				return nil, true
			}
			s.mode = snipEditCmd
			s.pending = sn
			s.input.SetValue(sn.Command)
			s.input.Placeholder = "remote command"
			s.input.Focus()
			return textinput.Blink, true
		case "d":
			sn, ok := s.selected()
			if !ok {
				return nil, true
			}
			return tea.Batch(func() tea.Msg {
				st, err := snippet.Load()
				if err != nil {
					return statusMsg{text: err.Error(), err: true}
				}
				if err := st.Remove(sn.Name); err != nil {
					return statusMsg{text: err.Error(), err: true}
				}
				return statusMsg{text: "deleted snippet " + sn.Name, err: false}
			}, s.load()), true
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

// onMouse selects the snippet under the cursor (a double click opens the
// "run on hosts" prompt, the enter action); in an input mode it places
// the text caret inside the field.
func (s *snippetsScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	row := bodyRow(m)
	if s.mode != snipBrowse {
		if row == 2 { // the input line under the mode title
			s.input.Focus()
			s.input.SetCursor(clickOffset(m.X, 0, s.input.Value()))
			return textinput.Blink, true
		}
		return nil, false
	}
	hit, double := listClick(&s.list, a, m)
	if !hit {
		return nil, false
	}
	if double {
		if sn, ok := s.selected(); ok {
			s.mode = snipRun
			s.input.SetValue("")
			s.input.Placeholder = "host names (space-separated) or 'all'"
			s.input.Focus()
			s.pending = sn
			return textinput.Blink, true
		}
	}
	return nil, true
}

type snipSavedMsg struct{ name string }

// submit advances the input modes: run → start job, new → name then
// command then save, edit → save command.
func (s *snippetsScreen) submit(a *App) tea.Cmd {
	val := strings.TrimSpace(s.input.Value())
	switch s.mode {
	case snipRun:
		if val == "" {
			return a.setStatus("type host names or 'all'", true)
		}
		targets, err := s.resolveTargets(val)
		if err != nil {
			return a.setStatus(err.Error(), true)
		}
		sn := s.pending
		s.mode = snipBrowse
		job := &logJob{
			title:  "snippet " + sn.Name + " → " + itoa(len(targets)) + " host(s)",
			origin: screenSnippets,
			fn: func(emit func(string)) error {
				failed := ops.Batch(targets, sn.Command, emit)
				if failed > 0 {
					return statusErrf("%d of %d host(s) failed", failed, len(targets))
				}
				return nil
			},
		}
		return nav(screenLog, job)

	case snipNewName:
		if !snippet.NameRe.MatchString(val) {
			return a.setStatus("invalid name — allowed: A-Z a-z 0-9 . _ -", true)
		}
		s.pending.Name = val
		s.mode = snipNewCmd
		s.input.SetValue("")
		s.input.Placeholder = "remote command"
		return textinput.Blink

	case snipNewCmd:
		if val == "" {
			return a.setStatus("command is required", true)
		}
		s.pending.Command = val
		return s.save(a)

	case snipEditCmd:
		if val == "" {
			return a.setStatus("command is required", true)
		}
		s.pending.Command = val
		return s.save(a)
	}
	return nil
}

func (s *snippetsScreen) resolveTargets(val string) ([]string, error) {
	if strings.EqualFold(val, "all") || val == "*" {
		store, err := host.Load()
		if err != nil {
			return nil, err
		}
		var out []string
		for _, h := range store.Hosts {
			out = append(out, h.Name)
		}
		if len(out) == 0 {
			return nil, statusErrf("inventory is empty — add a host first")
		}
		return out, nil
	}
	store, err := host.Load()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range strings.Fields(val) {
		if store.Find(name) == nil {
			return nil, statusErrf("host %q not found — run: nssh list", name)
		}
		out = append(out, name)
	}
	return out, nil
}

func (s *snippetsScreen) save(a *App) tea.Cmd {
	sn := s.pending
	return func() tea.Msg {
		st, err := snippet.Load()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		if err := st.Upsert(sn); err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		return snipSavedMsg{name: sn.Name}
	}
}

func (s *snippetsScreen) view(a *App) string {
	var b strings.Builder
	if s.mode != snipBrowse {
		switch s.mode {
		case snipRun:
			b.WriteString(styleDim.Render("Run "+styleKey.Render(s.pending.Name)+" on:") + "\n")
		case snipNewName:
			b.WriteString(styleDim.Render("New snippet — name:") + "\n")
		case snipNewCmd:
			b.WriteString(styleDim.Render("New snippet "+styleKey.Render(s.pending.Name)+" — command:") + "\n")
		case snipEditCmd:
			b.WriteString(styleDim.Render("Edit command of "+styleKey.Render(s.pending.Name)+":") + "\n")
		}
		b.WriteString("\n" + s.input.View() + "\n")
		b.WriteString("\n" + styleDim.Render("enter=confirm  esc=cancel"))
		return b.String()
	}
	if !s.loaded && len(s.list.Items()) == 0 {
		return styleDim.Render("loading snippets…")
	}
	if len(s.list.Items()) == 0 {
		return "\n  " + styleDim.Render("no snippets — press ") + styleKey.Render("n") +
			styleDim.Render(" to create one") + "\n"
	}
	return s.list.View()
}

func (s *snippetsScreen) helpLines() [][2]string {
	return [][2]string{
		{"enter/r", "run on hosts"},
		{"n", "new snippet"},
		{"e", "edit command"},
		{"d", "delete"},
		{"/", "filter"},
		{"esc", "back"},
	}
}

// statusErrf formats an error used inside jobs and validations.
func statusErrf(format string, args ...any) error {
	return &simpleErr{msg: fmt.Sprintf(format, args...)}
}

type simpleErr struct{ msg string }

func (e *simpleErr) Error() string { return e.msg }
