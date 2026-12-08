package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The frame every window sits in follows the shape of a desktop TUI:
//
//	header        — screen title + version
//	tab bar       — the windows, always visible (line tabLine)
//	separator
//	… body …      — the free area where the active window opens
//	separator
//	buttons       — the actions of the active window, always visible
//	status        — transient message / hint
//	global keys   — the bindings that work everywhere
//
// So the functions never disappear: the windows live in the tab bar on
// top, their actions in the button row at the bottom, whatever window
// happens to be open in the middle.

const (
	// chromeTop is the number of frame lines above a window's body:
	// header + tab bar + separator.
	chromeTop = 3

	// tabLine is the 0-based screen line of the tab bar.
	tabLine = 1
)

// windowTab is one window of the tab bar. digit switches to it from any
// screen that does not capture the key (a focused input field or a live
// session pane keeps it).
type windowTab struct {
	id    screenID
	digit string
	label string
}

// windowTabs lists the windows in tab order.
var windowTabs = []windowTab{
	{screenHome, "1", "Home"},
	{screenHosts, "2", "Hosts"},
	{screenQuick, "3", "Quick"},
	{screenSessions, "4", "Sessions"},
	{screenKeys, "5", "Keys"},
	{screenSnippets, "6", "Snippets"},
	{screenHistory, "7", "History"},
}

// windowKey maps a modifier+number combination onto its window. This is
// what makes a window reachable while an input field has focus — the
// plain digit is typed into the field there.
//
// Terminals disagree about ctrl+number: a legacy one sends a control
// byte (ctrl+2 → NUL, ctrl+4…7 → FS/GS/RS/US), ctrl+1 sends nothing at
// all and ctrl+3 is plain esc, while bubbletea never sees a distinct
// "ctrl+1" sequence. alt+number (ESC + digit) is the combination every
// terminal can actually send, so all seven windows have it; the control
// bytes are accepted where they exist.
func windowKey(k string) (screenID, bool) {
	switch k {
	case "ctrl+1", "alt+1":
		return screenHome, true
	case "ctrl+2", "ctrl+@", "alt+2":
		return screenHosts, true
	case "ctrl+3", "alt+3":
		return screenQuick, true
	case "ctrl+4", "ctrl+\\", "alt+4":
		return screenSessions, true
	case "ctrl+5", "ctrl+]", "alt+5":
		return screenKeys, true
	case "ctrl+6", "ctrl+^", "alt+6":
		return screenSnippets, true
	case "ctrl+7", "ctrl+_", "alt+7":
		return screenHistory, true
	}
	return 0, false
}

// tabSeg is the hit rectangle of one tab inside the tab bar line.
type tabSeg struct {
	id   screenID
	x, w int
}

// tabLayout renders the tab bar for width and reports where each tab
// sits, so a click can switch windows. The active window is drawn as a
// highlighted button; tabs that do not fit are cut off — the bar never
// wraps, that would push the whole frame apart.
func tabLayout(width int, active screenID) (string, []tabSeg) {
	if width < 1 {
		width = 1
	}
	var b strings.Builder
	var segs []tabSeg
	x := 0
	for i, t := range windowTabs {
		if i > 0 {
			sep := styleSep.Render(" │ ")
			b.WriteString(sep)
			x += 3
		}
		label := t.digit + " " + t.label
		styled := styleTab.Render(label)
		if t.id == active {
			styled = styleTabActive.Render(label)
		}
		segs = append(segs, tabSeg{id: t.id, x: x, w: lipgloss.Width(styled)})
		b.WriteString(styled)
		x += lipgloss.Width(styled)
	}
	return ansi.Truncate(b.String(), width, "…"), segs
}

// tabAt maps a column of the tab bar line to the window it belongs to.
func tabAt(segs []tabSeg, x int) (screenID, bool) {
	for _, s := range segs {
		if x >= s.x && x < s.x+s.w {
			return s.id, true
		}
	}
	return 0, false
}

// activeTab is the window the tab bar highlights: the current screen
// when it is a window itself, otherwise the window it was opened from
// (detail, form and log are pushed on top of a window).
func (a *App) activeTab() screenID {
	for _, t := range windowTabs {
		if t.id == a.current {
			return t.id
		}
	}
	for i := len(a.stack) - 1; i >= 0; i-- {
		for _, t := range windowTabs {
			if t.id == a.stack[i] {
				return t.id
			}
		}
	}
	return screenHome
}

// switchWindow opens a window from the tab bar or its digit. It is a
// fresh context: the back stack and any payload are dropped (the hidden
// whole-network scan keeps working — its payload is applied in onShow).
func (a *App) switchWindow(id screenID) tea.Cmd {
	a.stack = nil
	a.payload = nil
	a.helpOn = false
	if a.current == id {
		return nil
	}
	a.current = id
	return a.screens[id].onShow(a)
}

// actionButtons renders the actions of the active window for the bottom
// row of the frame: one button per help line ("desc (key)"), wrapped to
// the width so a busy screen never breaks the layout. With the help
// overlay open the buttons are replaced by the full key table.
func (a *App) actionButtons() string {
	s := a.screens[a.current]
	if a.helpOn {
		return helpText(s.helpLines(), true, a.globalHelp())
	}
	return chipRow(s.helpLines(), a.width)
}

// chipRow packs the help lines into buttons, greedily filling every row
// up to width. The first button is the primary action (highlighted),
// like the leftmost button of a toolbar.
func chipRow(lines [][2]string, width int) string {
	if len(lines) == 0 {
		return styleDim.Render("? help")
	}
	if width < 8 {
		width = 8
	}
	var rows []string
	var cur strings.Builder
	curW := 0
	for i, l := range lines {
		st := styleChip
		if i == 0 {
			st = styleChipFirst
		}
		chip := st.Render(l[1] + " (" + l[0] + ")")
		w := lipgloss.Width(chip)
		if curW > 0 && curW+1+w > width {
			rows = append(rows, cur.String())
			cur.Reset()
			curW = 0
		}
		if curW > 0 {
			cur.WriteString(" ")
			curW++
		}
		cur.WriteString(chip)
		curW += w
	}
	if curW > 0 {
		rows = append(rows, cur.String())
	}
	for i, r := range rows {
		// A single button wider than the window is clipped, never wrapped.
		rows[i] = ansi.Truncate(r, width, "…")
	}
	return strings.Join(rows, "\n")
}

// footerKeys is the always-visible bottom line: the keys that behave
// the same in every window.
var footerKeys = [][2]string{
	{"1-7 / alt+1-7", "switch window"},
	{"esc", "back"},
	{"q", "quit"},
	{"^c", "force quit"},
	{"?", "help"},
}

// footerKeysLine renders that line; while a live session pane owns the
// terminal the keys belong to the remote, so the line says so instead.
func (a *App) footerKeysLine() string {
	if a.rawKeys() {
		return styleDim.Render("keys go to the focused pane — ctrl+q closes the panes")
	}
	var parts []string
	for _, l := range footerKeys {
		parts = append(parts, styleHelpKey.Render(l[0])+" "+styleHelpDesc.Render(l[1]))
	}
	return ansi.Truncate(strings.Join(parts, "  "), a.width, "…")
}

// separator is the full-width rule between the frame and a body.
func separator(width int) string {
	if width < 1 {
		width = 1
	}
	return styleSep.Render(strings.Repeat("─", width))
}
