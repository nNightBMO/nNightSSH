// Package tui implements the nNightSSH terminal UI: a frame of always
// visible chrome (header, tab bar of windows, action buttons, status,
// global keys) around the window of the moment — hosts inventory, quick
// connect with the network scan, keys, snippets, history and multi-pane
// SSH sessions.
package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"nssh/internal/ops"
	"nssh/internal/scan"
)

// triplePressWindow is the maximum gap between the repeated presses of
// the hidden whole-network scan shortcut (Ctrl+ё ×3).
const triplePressWindow = 600 * time.Millisecond

// doubleClickWindow is the maximum gap between the two clicks that count
// as a double click (activate the selected row).
const doubleClickWindow = 500 * time.Millisecond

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
	quitArmed     bool // "press q/esc again" confirmation while busy

	// Triple-press bookkeeping of the hidden whole-network scan shortcut.
	ctrlCount int
	ctrlAt    time.Time

	// Double-click bookkeeping for the mouse bindings.
	clickAt     time.Time
	clickRowIdx int
	clickScreen screenID
	clickArmed  bool

	// agentStatus is filled asynchronously for the Home screen.
	agentStatus string
	agentOK     bool
}

// Run starts the TUI (main entry from the CLI root command). The mouse is
// enabled with cell motion: clicks and the wheel are reported, plain cursor
// movement is not (it would repaint on every pixel).
func Run(version string) error {
	a := newApp(version)
	p := tea.NewProgram(a, tea.WithAltScreen(), tea.WithMouseCellMotion())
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

// rawTerminal is implemented by screens that own the terminal outright
// (live SSH session panes): keys are forwarded to the remote instead of
// the global bindings, exactly like in tmux.
type rawTerminal interface{ rawTerminal() bool }

// mouseTarget is implemented by screens that map clicks onto their own
// widgets (menu rows, list items, form fields, scan results).
type mouseTarget interface {
	onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool)
}

// rawKeys reports whether the current screen is driving a remote shell.
func (a *App) rawKeys() bool {
	if r, ok := a.screens[a.current].(rawTerminal); ok {
		return r.rawTerminal()
	}
	return false
}

// remoteOwnsKeys reports whether a live session pane currently takes the
// keyboard. Unlike rawKeys it is false while a pane is still connecting
// or has already ended: those panes forward nothing, so the global
// bindings (window switching included) stay available.
func (a *App) remoteOwnsKeys() bool {
	if !a.rawKeys() {
		return false
	}
	s, ok := a.screens[screenSessions].(*sessionsScreen)
	return ok && s.livePaneFocused()
}

// connectInApp opens an interactive session inside the application: the
// target becomes a pane of the Sessions window instead of handing the
// terminal to the system ssh binary (which takes the whole screen away
// from nssh until the remote shell exits). A host the Go client cannot
// authenticate keeps its fallback — enter on the failed pane runs the
// system ssh for it.
func (a *App) connectInApp(request string) tea.Cmd {
	spec, err := ops.Resolve(request)
	if err != nil {
		return a.setStatus(err.Error(), true)
	}
	var cmds []tea.Cmd
	if a.current != screenSessions {
		// Switch first: the pane sizes itself from the frame the
		// Sessions window leaves for its body.
		cmds = append(cmds, a.switchWindow(screenSessions))
	}
	s := a.screens[screenSessions].(*sessionsScreen)
	cmds = append(cmds, s.startPane(a, spec, ""))
	return tea.Batch(cmds...)
}

// busy reports whether something still needs the process: a streaming
// operation or a session pane. While one is running, quitting asks for a
// second key press ("q = quit with confirmation").
func (a *App) busy() bool {
	if l, ok := a.screens[screenLog].(*logScreen); ok && l.running {
		return true
	}
	if s, ok := a.screens[screenSessions].(*sessionsScreen); ok && len(s.panes) > 0 {
		return true
	}
	return false
}

// armQuit allows the quit, or asks the user to repeat the key when an
// operation is still running. It returns true when quitting may proceed.
func (a *App) armQuit(key string) bool {
	if !a.busy() || a.quitArmed {
		return true
	}
	a.quitArmed = true
	a.status = fmt.Sprintf("an operation is still running — press %s again to quit", key)
	a.statusErr = true
	return false
}

func (a *App) setStatus(text string, isErr bool) tea.Cmd {
	return func() tea.Msg { return statusMsg{text: text, err: isErr} }
}

// clickRow records a click on row of the current screen and reports
// whether it is the second click within doubleClickWindow — screens use
// the first click to select and the second (double) one to activate.
func (a *App) clickRow(row int) bool {
	now := time.Now()
	if a.clickArmed && a.clickScreen == a.current && a.clickRowIdx == row &&
		now.Sub(a.clickAt) <= doubleClickWindow {
		a.clickArmed = false
		return true
	}
	a.clickArmed = true
	a.clickScreen = a.current
	a.clickRowIdx = row
	a.clickAt = now
	return false
}

// globalHelp reports whether the standard global key block belongs in the
// help of the current screen (live session panes own the terminal).
func (a *App) globalHelp() bool { return !a.rawKeys() }

// footerHeight returns the lines the frame occupies below a window's
// body (separator + action buttons + status + global keys); View must
// agree or the screens size their bodies wrong.
func (a *App) footerHeight() int {
	return 1 + lipgloss.Height(a.actionButtons()) + 1 + 1
}

// bodyHeight returns the vertical space available to a window's body,
// mirroring the layout math in View (chromeTop above, footer below).
func (a *App) bodyHeight() int {
	h := a.height - chromeTop - a.footerHeight()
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
				// esc on the root screen quits (with confirmation while
				// an operation is still running).
				if a.current == screenHome {
					if !a.armQuit("esc") {
						return a, nil
					}
					a.quitting = true
					return a, tea.Quit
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

	case scanEventMsg, scanClosedMsg, scanPlanMsg:
		// The scan event chain also keeps running while another screen is
		// open (the sweep is independent of what is on display); the panel
		// lives on the Quick connect screen now.
		cmd, _ := a.screens[screenQuick].update(a, m)
		return a, cmd

	case tea.KeyMsg:
		// Any key other than a quit key disarms the confirmation.
		if k := m.String(); k != "q" && k != "esc" {
			a.quitArmed = false
		}
		// ctrl+c force-quits everywhere except when a live session pane
		// owns the terminal (the remote shell needs it, as in tmux).
		if m.String() == "ctrl+c" && !a.rawKeys() {
			a.quitting = true
			return a, tea.Quit
		}
		// Hidden shortcut — kept as a code comment on purpose: it is not
		// in the README and not in the in-app help table. Pressing
		// Ctrl+ё three times in a row (Ctrl+` on an English layout; the
		// key sends byte 0x00, which bubbletea reports as "ctrl+@")
		// opens the whole-network scan in the Quick connect panel: every
		// subnet of every interface, not just the local network. Three
		// presses within ~600 ms.
		if m.String() == "ctrl+@" && !a.rawKeys() {
			now := time.Now()
			if now.Sub(a.ctrlAt) > triplePressWindow {
				a.ctrlCount = 0
			}
			a.ctrlCount++
			a.ctrlAt = now
			if a.ctrlCount >= 3 {
				a.ctrlCount = 0
				return a, tea.Batch(
					nav(screenQuick, scan.ScopeAll),
					a.setStatus("scanning every interface…", false),
				)
			}
			// Fewer than three presses: byte 0x00 is also what a
			// terminal sends for ctrl+2, so let it fall through and
			// switch to window 2 instead of swallowing it.
		}
		// Window switching with a modifier runs before the screen sees
		// the key, so a focused input field cannot swallow it (the plain
		// digit still types there). A live session pane keeps its keys —
		// tmux-style, the remote shell needs them.
		if !a.remoteOwnsKeys() {
			if id, ok := windowKey(m.String()); ok {
				return a, a.switchWindow(id)
			}
		}
		// Global keys first only when the current screen did not consume
		// them — screens see the message first.
		if cmd, handled := a.screens[a.current].update(a, m); handled {
			return a, cmd
		}
		switch m.String() {
		case "ctrl+c":
			// A pane without a live stream did not take it: still quit.
			a.quitting = true
			return a, tea.Quit
		case "q":
			if !a.armQuit("q") {
				return a, nil
			}
			a.quitting = true
			return a, tea.Quit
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
		// Window digits: the tab bar's 1..7 jump straight to a window
		// when the screen did not take the key (inputs and live panes
		// keep their digits).
		if k := m.String(); len(k) == 1 && k >= "1" && k <= "7" {
			for _, t := range windowTabs {
				if t.digit == k {
					return a, a.switchWindow(t.id)
				}
			}
		}
		return a, nil

	case tea.MouseMsg:
		// The wheel scrolls: inside a live session pane it moves the
		// pane's scrollback, everywhere else it becomes an up/down key
		// (list selection, log scrolling, form fields, …).
		if m.Button == tea.MouseButtonWheelUp || m.Button == tea.MouseButtonWheelDown {
			if a.rawKeys() {
				ss := a.screens[screenSessions].(*sessionsScreen)
				if m.Button == tea.MouseButtonWheelUp {
					ss.scroll(3)
				} else {
					ss.scroll(-3)
				}
				return a, nil
			}
			key := tea.KeyDown
			if m.Button == tea.MouseButtonWheelUp {
				key = tea.KeyUp
			}
			return a.Update(tea.KeyMsg{Type: key})
		}
		// Only an explicit left-button press means "activate"; motion and
		// release events are ignored (X10 terminals only send the press).
		if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft {
			return a, nil
		}
		// The tab bar is frame chrome: a click on a window switches to it
		// whatever screen is open (the free area below is where the
		// window then appears).
		if m.Y == tabLine {
			_, segs := tabLayout(a.width, a.activeTab())
			if id, ok := tabAt(segs, m.X); ok {
				return a, a.switchWindow(id)
			}
			return a, nil
		}
		if t, ok := a.screens[a.current].(mouseTarget); ok {
			cmd, _ := t.onMouse(a, m)
			return a, cmd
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

	// Top of the frame: header, the always-visible tab bar, a rule.
	tabs, _ := tabLayout(a.width, a.activeTab())
	lines := []string{
		header(title, a.version, a.width),
		tabs,
		separator(a.width),
	}

	// The footer decides how much room the body gets.
	bodyH := a.bodyHeight()
	lines = append(lines, fitHeight(body, bodyH)...)

	// Bottom of the frame: rule, action buttons, status, global keys.
	lines = append(lines, separator(a.width))
	lines = append(lines, strings.Split(a.actionButtons(), "\n")...)

	status := styleStatus.Render(a.status)
	if a.statusErr {
		status = styleErr.Render(a.status)
	}
	lines = append(lines, status)
	lines = append(lines, a.footerKeysLine())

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
// when the overlay is toggled with '?'. global adds the block of keys
// that work the same on every screen.
func helpText(lines [][2]string, full, global bool) string {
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
	if global {
		b.WriteString("\n" + styleDim.Render("every screen:"))
		for _, l := range globalHelpLines {
			b.WriteString("\n  ")
			b.WriteString(styleHelpKey.Render(padRight(l[0], 10)))
			b.WriteString(styleHelpDesc.Render(l[1]))
		}
	}
	return b.String()
}

// globalHelpLines is the key scheme shared by every screen: esc always goes
// back, q always quits, ctrl+c always force-quits, ? toggles this table,
// 1-7 pick a window from the tab bar.
var globalHelpLines = [][2]string{
	{"ctrl+c", "quit now (force)"},
	{"q", "quit — press twice while an operation runs"},
	{"esc", "back / cancel input — quits on the home screen"},
	{"?", "show or hide this table"},
	{"1-7", "switch window (tab bar on top)"},
	{"alt+1-7", "switch window even while typing (ctrl+4-7 too)"},
}

// globalListKey reports whether a key on a bubbles-list screen must be
// handled by the global layer (q = quit, ? = help, esc = back) instead
// of the list. An applied filter keeps esc for itself (clear filter).
func globalListKey(l *list.Model, m tea.KeyMsg) bool {
	switch m.String() {
	case "q", "?":
		return true
	case "esc":
		return l.FilterState() != list.FilterApplied
	}
	return false
}

func padRight(s string, n int) string {
	w := lipgloss.Width(s)
	if w >= n {
		return s
	}
	return s + strings.Repeat(" ", n-w)
}
