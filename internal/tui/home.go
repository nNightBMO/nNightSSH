package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/config"
	"nssh/internal/host"
	"nssh/internal/ssh"
)

// agentMsg carries the ssh-agent probe result to the Home screen.
type agentMsg struct {
	text string
	ok   bool
}

type menuItem struct {
	label  string
	key    string
	target screenID
}

type homeScreen struct {
	cursor int
	recent []string
	width  int
}

var homeMenu = []menuItem{
	{label: "Hosts", key: "h", target: screenHosts},
	{label: "Quick connect", key: "c", target: screenQuick},
	{label: "Sessions", key: "x", target: screenSessions},
	{label: "Snippets", key: "s", target: screenSnippets},
	{label: "History", key: "y", target: screenHistory},
	{label: "Keys", key: "k", target: screenKeys},
}

func (s *homeScreen) title() string { return "Home" }

func (s *homeScreen) onShow(a *App) tea.Cmd {
	return tea.Batch(s.loadRecent(), probeAgent())
}

func (s *homeScreen) loadRecent() tea.Cmd {
	return func() tea.Msg {
		cfg, err := config.Load()
		if err != nil {
			return nil
		}
		// Only show recent hosts that still exist.
		store, err := host.Load()
		if err != nil {
			return nil
		}
		var recent []string
		for _, name := range cfg.Recent {
			if store.Find(name) != nil {
				recent = append(recent, name)
			}
		}
		return recentMsg(recent)
	}
}

// recentMsg updates the Home recent list.
type recentMsg []string

func probeAgent() tea.Cmd {
	return func() tea.Msg {
		keys, err := ssh.AgentStatus()
		switch {
		case err != nil:
			return agentMsg{text: err.Error(), ok: false}
		case len(keys) == 0:
			return agentMsg{text: "ssh-agent: running, no keys loaded", ok: true}
		default:
			return agentMsg{text: "ssh-agent: running, " + plural(len(keys), "key") + " loaded", ok: true}
		}
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return itoa(n) + " " + word + "s"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func (s *homeScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case recentMsg:
		s.recent = m
		return nil, true
	case agentMsg:
		a.agentStatus, a.agentOK = m.text, m.ok
		return nil, true
	case tea.KeyMsg:
		switch m.String() {
		case "up":
			if s.cursor > 0 {
				s.cursor--
			}
			return nil, true
		case "down":
			if s.cursor < len(homeMenu)-1 {
				s.cursor++
			}
			return nil, true
		case "enter":
			item := homeMenu[s.cursor]
			return nav(item.target, nil), true
		case "h", "c", "x", "s", "y", "k":
			for i, item := range homeMenu {
				if item.key == m.String() {
					s.cursor = i
					return nav(item.target, nil), true
				}
			}
			return nil, true
		}
	}
	return nil, false
}

// onMouse opens the menu row under the cursor (a menu is short enough
// that a single click activates an item).
func (s *homeScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	row := bodyRow(m) // header + blank line above the body
	if row < homeMenuFirstLine || row >= homeMenuFirstLine+len(homeMenu) {
		return nil, false
	}
	s.cursor = row - homeMenuFirstLine
	return nav(homeMenu[s.cursor].target, nil), true
}

// homeMenuFirstLine is the body line of the first menu entry.
const homeMenuFirstLine = 5 // title + blank + agent + blank + "menu:"

func (s *homeScreen) view(a *App) string {
	var b strings.Builder
	b.WriteString(styleTitle.Render("nNightSSH") + styleDim.Render("  ·  SSH connection manager") + "\n\n")

	agent := styleDim.Render("checking ssh-agent…")
	if a.agentStatus != "" {
		agent = styleOK.Render("● ") + styleDim.Render(a.agentStatus)
		if !a.agentOK {
			agent = styleErr.Render("○ ") + styleDim.Render(a.agentStatus)
		}
	}
	b.WriteString(agent + "\n\n")

	b.WriteString(styleDim.Render("menu:") + "\n")
	for i, item := range homeMenu {
		cursor := "  "
		label := item.label
		if i == s.cursor {
			cursor = styleSelected.Render("❯ ")
			label = styleSelected.Render(item.label)
		}
		b.WriteString(cursor + label + styleDim.Render("  ("+item.key+")") + "\n")
	}

	if len(s.recent) > 0 {
		b.WriteString("\n" + styleDim.Render("recent:") + " ")
		for i, name := range s.recent {
			if i > 0 {
				b.WriteString(styleDim.Render(", "))
			}
			b.WriteString(styleKey.Render(name))
		}
	}
	return b.String()
}

func (s *homeScreen) helpLines() [][2]string {
	// esc/q/? live in the frame's key line now, so only the menu
	// bindings belong in the button row.
	return [][2]string{
		{"↑/↓", "navigate"},
		{"enter", "open selection"},
		{"h c x s y k", "jump directly"},
	}
}
