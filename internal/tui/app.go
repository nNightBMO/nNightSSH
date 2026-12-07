// Package tui implements the nNightSSH terminal UI: a screen router with
// hosts inventory, quick connect, keys, snippets, history and multi-pane
// SSH sessions.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// screenID identifies a screen in the router.
type screenID int

const (
	screenHome screenID = iota
	screenHosts
	screenDetail
	screenQuick
	screenForm
	screenLog
	screenKeys
	screenSnippets
	screenHistory
	screenSessions
)

// screen is one TUI screen. update returns whether the message was
// consumed (unhandled keys fall through to global bindings).
type screen interface {
	title() string
	onShow(a *App) tea.Cmd
	update(a *App, msg tea.Msg) (tea.Cmd, bool)
	view(a *App) string
	helpLines() [][2]string
}

// navMsg switches screens, optionally carrying a payload (host name, ...).
type navMsg struct {
	target  screenID
	payload any
	push    bool // true = push current on the back stack
}

// statusMsg shows a transient status line.
type statusMsg struct {
	text string
	err  bool
}

// App is the root model: screen registry, navigation stack and layout.
type App struct {
	version string
	screens map[screenID]screen
	current screenID
	stack   []screenID
	payload any

	width, height int
	status        string
	statusErr     bool
	helpOn        bool
	quitting      bool

	// agentStatus is filled asynchronously for the Home screen.
	agentStatus string
	agentOK     bool
}

// Run starts the TUI (main entry from the CLI root command).
func Run(version string) error {
	a := newApp(version)
	p := tea.NewProgram(a, tea.WithAltScreen())
	_, err := p.Run()
	// Tear down any live SSH sessions (their goroutines and sockets).
	a.screens[screenSessions].(*sessionsScreen).shutdown()
	return err
}

func newApp(version string) *App {
	a := &App{
		version: version,
		screens: map[screenID]screen{},
		current: screenHome,
		width:   80,
		height:  24,
	}
	a.screens[screenHome] = &homeScreen{}
	a.screens[screenHosts] = newHostsScreen()
	a.screens[screenDetail] = &detailScreen{}
	a.screens[screenQuick] = newQuickScreen()
	a.screens[screenForm] = &formScreen{}
	a.screens[screenLog] = newLogScreen()
	a.screens[screenKeys] = newKeysScreen()
	a.screens[screenSnippets] = newSnippetsScreen()
	a.screens[screenHistory] = newHistoryScreen()
	a.screens[screenSessions] = newSessionsScreen()
	return a
}

// nav requests a screen transition (payload travels with it).
func nav(target screenID, payload any) tea.Cmd {
	return func() tea.Msg { return navMsg{target: target, payload: payload, push: true} }
}

// navBack pops the back stack (esc).
func navBack() tea.Cmd {
	return func() tea.Msg { return navMsg{push: false} }
}

func (a *App) setStatus(text string, isErr bool) tea.Cmd {
	return func() tea.Msg { return statusMsg{text: text, err: isErr} }
}

// bodyHeight returns the vertical space available to a screen's body,
// mirroring the layout math in View (header + blank + footer).
func (a *App) bodyHeight() int {
	footerH := 2 // help line + status
	if a.helpOn {
		footerH += len(a.screens[a.current].helpLines()) + 2
	}
	h := a.height - 2 - footerH - 1 // header line + blank line
	if h < 3 {
		h = 3
	}
	return h
}

func (a *App) Init() tea.Cmd {
	return a.screens[screenHome].onShow(a)
}

func (a *App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = m.Width, m.Height
		// Broadcast to every screen: viewports sized only once at creation
		// end up with a zero size (a real bug seen in nNightGit).
		var cmds []tea.Cmd
		for _, s := range a.screens {
			if c, _ := s.update(a, m); c != nil {
				cmds = append(cmds, c)
			}
		}
		return a, tea.Batch(cmds...)

	case navMsg:
		if m.push {
			if m.target != a.current {
				a.stack = append(a.stack, a.current)
			}
		} else {
			if len(a.stack) == 0 {
				// esc on the root screen
				if a.current == screenHome {
					return a, nil
				}
				m.target = screenHome
			} else {
				m.target = a.stack[len(a.stack)-1]
				a.stack = a.stack[:len(a.stack)-1]
			}
		}
		a.current = m.target
		a.payload = m.payload
		a.helpOn = false
		return a, a.screens[a.current].onShow(a)

	case statusMsg:
		a.status, a.statusErr = m.text, m.err
		return a, nil

	case formSavedMsg:
		return a, tea.Batch(
			func() tea.Msg { return statusMsg{text: "saved " + m.name, err: false} },
			navBack(),
		)

	case logLinesMsg, logDoneMsg:
		// A job keeps streaming even when the user left the log screen:
		// always forward these to the log screen so its read chain never
		// stalls (a stalled chain would deadlock the emit callback).
		cmd, _ := a.screens[screenLog].update(a, m)
		return a, cmd

	case sessOutputMsg, sessEventMsg:
		// Same reasoning as the log screen: the sessions event-wait chain
		// must keep running regardless of which screen is visible.
		cmd, _ := a.screens[screenSessions].update(a, m)
		return a, cmd

	case tea.KeyMsg:
		// Global keys first only when the current screen did not consume
		// them — screens see the message first.
		if cmd, handled := a.screens[a.current].update(a, m); handled {
			return a, cmd
		}
		switch m.String() {
		case "ctrl+c":
			a.quitting = true
			return a, tea.Quit
		case "q":
			if a.current == screenHome {
				a.quitting = true
				return a, tea.Quit
			}
			// Elsewhere q is a screen-local key; ignore if unhandled.
			return a, nil
		case "?":
			a.helpOn = !a.helpOn
			return a, nil
		case "esc":
			if a.helpOn {
				a.helpOn = false
				return a, nil
			}
			return a, navBack()
		}
		return a, nil

	default:
		if cmd, _ := a.screens[a.current].update(a, m); cmd != nil {
			return a, cmd
		}
		return a, nil
	}
}

func (a *App) View() string {
	if a.quitting {
		return ""
	}
	s := a.screens[a.current]
	title := s.title()
	if a.current == screenDetail {
		if name, ok := a.payload.(string); ok && name != "" {
			title = fmt.Sprintf("Host · %s", name)
		}
	}
	body := s.view(a)

	lines := []string{header(title, a.version, a.width)}
	lines = append(lines, "")

	// Body fills the space between header and footer.
	footerH := 2 // help line + status
	if a.helpOn {
		footerH += len(s.helpLines()) + 2
	}
	bodyH := a.height - len(lines) - footerH - 1
	if bodyH < 3 {
		bodyH = 3
	}
	lines = append(lines, fitHeight(body, bodyH)...)
	lines = append(lines, "")

	helpTxt := helpText(s.helpLines(), a.helpOn)
	lines = append(lines, helpTxt)

	status := styleStatus.Render(a.status)
	if a.statusErr {
		status = styleErr.Render(a.status)
	}
	lines = append(lines, status)

	out := strings.Join(lines, "\n")
	// Hard clip: never exceed the terminal height (scrolling garbage).
	rendered := lipgloss.NewStyle().MaxHeight(a.height).Render(out)
	return rendered
}

// fitHeight pads or truncates body lines to exactly h lines.
func fitHeight(body string, h int) []string {
	lines := strings.Split(body, "\n")
	if len(lines) > h {
		return lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return lines
}

// helpText renders the footer: one compact line normally, the full table
// when the overlay is toggled with '?'.
func helpText(lines [][2]string, full bool) string {
	if len(lines) == 0 {
		return styleDim.Render("? help")
	}
	if !full {
		var parts []string
		for _, l := range lines {
			parts = append(parts, styleHelpKey.Render(l[0])+" "+styleHelpDesc.Render(l[1]))
		}
		return strings.Join(parts, "  ")
	}
	var b strings.Builder
	b.WriteString(styleDim.Render("keys:"))
	for _, l := range lines {
		b.WriteString("\n  ")
		b.WriteString(styleHelpKey.Render(padRight(l[0], 10)))
		b.WriteString(styleHelpDesc.Render(l[1]))
	}
	return b.String()
}

func padRight(s string, n int) string {
	w := lipgloss.Width(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}
