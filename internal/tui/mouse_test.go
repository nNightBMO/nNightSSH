package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// pressAt builds a left-button press at a screen cell (0-based, the SGR
// protocol on the wire is 1-based).
func pressAt(x, y int) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}
}

// wheel builds a wheel event (the App turns it into arrow keys).
func wheel(down bool) tea.MouseMsg {
	b := tea.MouseButtonWheelUp
	if down {
		b = tea.MouseButtonWheelDown
	}
	return tea.MouseMsg{Button: b}
}

type mItem string

func (i mItem) Title() string       { return string(i) }
func (i mItem) Description() string { return "" }
func (i mItem) FilterValue() string { return string(i) }

// The click mapping relies on the exact bubbles-list geometry: title bar
// (2 lines) + status bar (2 lines), then one row per item every
// listStride lines, page by page.
func TestListRowAtGeometry(t *testing.T) {
	var items []list.Item
	for i := 0; i < 12; i++ {
		items = append(items, mItem(fmt.Sprintf("item%d", i)))
	}
	l := list.New(items, list.NewDefaultDelegate(), 78, 18)
	l.SetShowHelp(false)
	l.SetSize(78, 18)
	if l.Paginator.PerPage != 4 {
		t.Fatalf("fixture changed: PerPage = %d, want 4", l.Paginator.PerPage)
	}

	for i := 0; i < l.Paginator.PerPage; i++ {
		row := listFirstLine + i*listStride
		got, ok := listRowAt(&l, row)
		if !ok || got != i {
			t.Fatalf("row %d → (%d, %v), want (%d, true)", row, got, ok, i)
		}
	}
	if _, ok := listRowAt(&l, listFirstLine-1); ok {
		t.Fatal("a row in the title bar must not hit an item")
	}
	if _, ok := listRowAt(&l, listFirstLine+1); ok {
		t.Fatal("the padding row between two items must not hit")
	}
	if _, ok := listRowAt(&l, listFirstLine+l.Paginator.PerPage*listStride); ok {
		t.Fatal("the pagination row below the last item of the page must not hit")
	}

	// The second page maps to the items after the first four.
	l.Select(4)
	got, ok := listRowAt(&l, listFirstLine)
	if !ok || got != 4 {
		t.Fatalf("page 1, row %d → (%d, %v), want (4, true)", listFirstLine, got, ok)
	}
	// Selection sticks so the screens' enter action sees the clicked row.
	if idx := l.Index(); idx != 4 {
		t.Fatalf("Index() = %d, want 4", idx)
	}
}

// A double click is two presses on the same row of the same screen within
// doubleClickWindow; anything else is just another first click.
func TestClickRowDoubleWindow(t *testing.T) {
	a := newApp("test")
	if a.clickRow(3) {
		t.Fatal("the first click must not count as a double click")
	}
	if !a.clickRow(3) {
		t.Fatal("the second click on the same row must double")
	}
	if a.clickRow(3) {
		t.Fatal("a double click must be consumed (no triple)")
	}
	if a.clickRow(4) {
		t.Fatal("a different row must start over")
	}
	// A stale first click expires with the window.
	a.clickRow(5)
	a.clickAt = a.clickAt.Add(-2 * doubleClickWindow)
	if a.clickRow(5) {
		t.Fatal("a click after the window must not double")
	}
}

// A click on a Home menu row opens that screen (single click activates).
func TestHomeClickOpensScreen(t *testing.T) {
	a := newApp("test")
	// "Keys" is menu row 5 → body line 10 → screen line 13 → SGR row 14.
	_, cmd := a.Update(pressAt(5, 13))
	feedNav(t, a, cmd)
	if a.current != screenKeys {
		t.Fatalf("clicking the Keys row opened %v, want the keys screen", a.current)
	}
}

// The wheel becomes arrow keys: on Home it moves the menu selection.
func TestWheelMovesSelection(t *testing.T) {
	a := newApp("test")
	home := a.screens[screenHome].(*homeScreen)

	_, _ = a.Update(wheel(true))
	if home.cursor != 1 {
		t.Fatalf("wheel down → cursor %d, want 1", home.cursor)
	}
	_, _ = a.Update(wheel(true))
	if home.cursor != 2 {
		t.Fatalf("wheel down → cursor %d, want 2", home.cursor)
	}
	_, _ = a.Update(wheel(false))
	if home.cursor != 1 {
		t.Fatalf("wheel up → cursor %d, want 1", home.cursor)
	}
	// Wheel events without a left press never open a screen.
	if a.current != screenHome {
		t.Fatal("the wheel must only move the selection")
	}
}

// tab in Quick connect moves the keys into the embedded scan panel and
// plans a LAN sweep; a click on the input block returns to the input.
func TestQuickTabFocusesScanPanel(t *testing.T) {
	a := newApp("test")
	feedNav(t, a, nav(screenQuick, nil))
	q := a.screens[screenQuick].(*quickScreen)
	if q.focus != quickInput {
		t.Fatalf("focus = %v on entry, want the input line", q.focus)
	}

	// The plan command is deliberately not executed: unit tests must not
	// touch the network.
	_, cmd := a.Update(tea.KeyMsg{Type: tea.KeyTab})
	if cmd == nil {
		t.Fatal("tab into an idle panel must start a sweep")
	}
	if q.focus != quickScan {
		t.Fatalf("focus = %v after tab, want the scan panel", q.focus)
	}
	if q.panel.phase != scanPhasePlanning {
		t.Fatalf("panel phase = %v, want planning", q.panel.phase)
	}

	// The input block starts at body line 2 (screen line 5): click it.
	_, _ = a.Update(pressAt(10, 5))
	if q.focus != quickInput {
		t.Fatalf("focus = %v after clicking the input, want the input line", q.focus)
	}
}

// A click on a form row focuses that field and clamps the caret column.
func TestFormClickFocusesField(t *testing.T) {
	a := newApp("test")
	feedNav(t, a, nav(screenForm, nil))
	f := a.screens[screenForm].(*formScreen)
	if len(f.fields) != 8 {
		t.Fatalf("fixture changed: %d form fields, want 8", len(f.fields))
	}
	// Field rows start at body line 2; field 3 (Port) is on screen line 8.
	// The input of a row starts after "❯ " + the widest label + two spaces
	// (2 + 27 + 2 = 31 cells), so column 40 is 9 cells into a 2-char value.
	_, _ = a.Update(pressAt(40, 8))
	if f.idx != 3 {
		t.Fatalf("focused field %d, want 3 (Port)", f.idx)
	}
	if pos := f.fields[3].input.Position(); pos != 2 {
		t.Fatalf("caret at %d, want clamped to the end of \"22\"", pos)
	}
}

// The inline "new key name" field of the Keys screen renders even when
// the inventory is empty (the empty state advertises the g key) and a
// click focuses it.
func TestKeysGenInputRendersWithEmptyList(t *testing.T) {
	a := newApp("test")
	feedNav(t, a, nav(screenKeys, nil))
	k := a.screens[screenKeys].(*keysScreen)
	k.mode = keyGenName
	k.input.SetValue("")

	if v := k.view(a); !strings.Contains(v, "new key name:") {
		t.Fatalf("the generate field must render with an empty list:\n%s", v)
	}
	// Empty list: agent(0), blank(1), empty-state(2), field(3) → screen Y=6.
	_, _ = a.Update(pressAt(10, 6))
	if !k.input.Focused() {
		t.Fatal("clicking the generate field must focus it")
	}
}

// The passphrase prompt of the Keys screen opens for an encrypted key and
// esc returns to the mode it was opened from.
func TestKeysPassPromptFlow(t *testing.T) {
	a := newApp("test")
	k := a.screens[screenKeys].(*keysScreen)

	cmd := k.askPass(a, keyPassImport, "/tmp/nonexistent-key")
	if cmd == nil {
		t.Fatal("opening the prompt must report its status")
	}
	if k.mode != keyPass {
		t.Fatalf("mode = %v, want the passphrase prompt", k.mode)
	}
	if _, handled := k.update(a, kEsc()); !handled || k.mode != keyImportPick {
		t.Fatalf("esc → (mode %v, handled), want the import picker", k.mode)
	}

	k.askPass(a, keyPassAgent, "/tmp/nonexistent-key")
	if _, handled := k.update(a, kEsc()); !handled || k.mode != keyBrowse {
		t.Fatalf("esc → (mode %v, handled), want the key list", k.mode)
	}
}

// The tab bar is frame chrome: a click on a window switches to it from
// wherever the app is, a click between two tabs does nothing.
func TestTabBarClickSwitchesWindow(t *testing.T) {
	a := newApp("test")
	_, _ = a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})

	_, segs := tabLayout(a.width, a.activeTab())
	var keysX, keysW int
	for _, s := range segs {
		if s.id == screenKeys {
			keysX, keysW = s.x, s.w
		}
	}
	if keysW == 0 {
		t.Fatal("the Keys tab must be on the bar")
	}
	_, cmd := a.Update(pressAt(keysX+1, tabLine))
	feedNav(t, a, cmd)
	if a.current != screenKeys {
		t.Fatalf("tab click opened %v, want the keys window", a.current)
	}

	// The separator right after a tab belongs to no window.
	_, cmd = a.Update(pressAt(keysX+keysW, tabLine))
	feedNav(t, a, cmd)
	if a.current != screenKeys {
		t.Fatalf("a click on the separator moved to %v", a.current)
	}
}

// Digits 1-7 switch windows, but a focused input keeps them as text.
func TestDigitSwitchesWindow(t *testing.T) {
	a := newApp("test")

	_, cmd := a.Update(kRune('3'))
	feedNav(t, a, cmd)
	if a.current != screenQuick {
		t.Fatalf("digit 3 opened %v, want the quick connect window", a.current)
	}
	// The quick input is focused: its own digits stay in the field.
	q := a.screens[screenQuick].(*quickScreen)
	_, _ = a.Update(kRune('7'))
	if a.current != screenQuick {
		t.Fatal("a digit typed into an input must not switch windows")
	}
	if !strings.Contains(q.input.Value(), "7") {
		t.Fatalf("input = %q, want the digit to land there", q.input.Value())
	}

	// esc leaves the input for the home window, digit 5 opens Keys.
	_, cmd = a.Update(kEsc())
	feedNav(t, a, cmd)
	_, cmd = a.Update(kRune('5'))
	feedNav(t, a, cmd)
	if a.current != screenKeys {
		t.Fatalf("digit 5 opened %v, want the keys window", a.current)
	}
}

// The frame is exactly as tall as the terminal: header, tab bar and a
// rule on top, the window body in the free area, then the rule, the
// buttons, the status line and the global keys.
func TestViewFrameLayout(t *testing.T) {
	a := newApp("test")
	_, _ = a.Update(tea.WindowSizeMsg{Width: 120, Height: 40})

	lines := strings.Split(a.View(), "\n")
	if len(lines) != 40 {
		t.Fatalf("frame renders %d lines, want the full height 40", len(lines))
	}
	plain := make([]string, len(lines))
	for i, l := range lines {
		plain[i] = StripPlain(l)
	}
	if !strings.Contains(plain[0], "nNightSSH") {
		t.Fatalf("header line: %q", plain[0])
	}
	if !strings.Contains(plain[tabLine], "1 Home") || !strings.Contains(plain[tabLine], "7 History") {
		t.Fatalf("tab bar line: %q", plain[tabLine])
	}
	if strings.Trim(plain[chromeTop-1], "─") != "" {
		t.Fatalf("want a rule under the tab bar, got %q", plain[chromeTop-1])
	}
	if strings.Trim(plain[len(plain)-4], "─") != "" {
		t.Fatalf("want a rule above the buttons, got %q", plain[len(plain)-4])
	}
	if !strings.Contains(plain[len(plain)-3], "navigate (↑/↓)") {
		t.Fatalf("button row: %q", plain[len(plain)-3])
	}
	if !strings.Contains(plain[len(plain)-1], "switch window") {
		t.Fatalf("key line: %q", plain[len(plain)-1])
	}
}

// A busy screen wraps its buttons instead of pushing the frame apart,
// and a single button wider than the window is clipped, never wrapped.
func TestChipRowWrapsToWidth(t *testing.T) {
	help := [][2]string{
		{"ctrl+n", "new pane (split)"},
		{"ctrl+w", "close pane"},
		{"ctrl+arrows", "focus pane"},
		{"shift+tab", "next pane"},
		{"shift+↑/↓", "scroll history"},
		{"ctrl+q", "close all and leave"},
		{"enter", "open error pane with system ssh"},
	}
	rows := strings.Split(chipRow(help, 40), "\n")
	if len(rows) < 2 {
		t.Fatalf("a busy action list must wrap at width 40: %q", rows)
	}
	for _, r := range rows {
		if w := ansi.StringWidth(r); w > 40 {
			t.Fatalf("row %q is %d cells wide, want at most 40", r, w)
		}
	}
}
