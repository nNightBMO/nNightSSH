package tui

import (
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/host"
	"nssh/internal/scan"
)

func kEsc() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyEsc} }

func kRune(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func kCtrlC() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyCtrlC} }

// press sends one key and feeds the message of the produced command back
// into the app, the way the bubbletea runtime does with single commands.
// It returns both commands so tests can look for tea.Quit.
func press(t *testing.T, a *App, k tea.KeyMsg) (tea.Cmd, tea.Cmd) {
	t.Helper()
	m, cmd := a.Update(k)
	if m != a {
		t.Fatalf("app model was replaced: %T", m)
	}
	if cmd == nil {
		return nil, nil
	}
	msg := cmd()
	if msg == nil {
		return cmd, nil
	}
	_, cmd2 := a.Update(msg)
	return cmd, cmd2
}

// isQuit reports whether one of the commands quits the program.
func isQuit(cmds ...tea.Cmd) bool {
	for _, c := range cmds {
		if c == nil {
			continue
		}
		if _, ok := c().(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

// esc on the home screen quits — it used to be silently swallowed.
func TestEscQuitsOnHome(t *testing.T) {
	a := newApp("test")
	c1, c2 := press(t, a, kEsc())
	if !a.quitting {
		t.Fatal("esc on the home screen must quit the app")
	}
	if !isQuit(c1, c2) {
		t.Fatal("expected a tea.Quit command")
	}
}

// esc anywhere else goes one screen back (quick connect used to eat it).
func TestEscGoesBack(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('c')) // home -> quick connect
	if a.current != screenQuick {
		t.Fatalf("expected the quick screen, got %v", a.current)
	}
	press(t, a, kEsc())
	if a.quitting {
		t.Fatal("esc in quick connect must go back, not quit")
	}
	if a.current != screenHome {
		t.Fatalf("expected home after esc, got %v", a.current)
	}
}

// esc on a list screen must leave the screen, not quit the app (the
// bubbles/list quit binding used to swallow it).
func TestEscOnListScreenGoesBack(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('h')) // home -> hosts
	if a.current != screenHosts {
		t.Fatalf("expected the hosts screen, got %v", a.current)
	}
	press(t, a, kEsc())
	if a.quitting {
		t.Fatal("esc on the hosts screen must go back, not quit")
	}
	if a.current != screenHome {
		t.Fatalf("expected home after esc, got %v", a.current)
	}
}

// while the list filter is being typed, esc cancels the filter only.
func TestEscCancelsFilterInsteadOfNavigating(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('h'))
	// the filter key needs at least one item in the list
	a.screens[screenHosts].(*hostsScreen).list.SetItems(
		[]list.Item{hostItem{h: host.Host{Name: "one", Hostname: "1.2.3.4"}}})
	press(t, a, kRune('/'))
	press(t, a, kEsc())
	if a.current != screenHosts {
		t.Fatalf("esc in the filter must stay on hosts, got %v", a.current)
	}
	if a.quitting {
		t.Fatal("esc in the filter must not quit")
	}
}

// esc with an applied filter clears the filter before going back.
func TestEscClearsAppliedFilter(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('h'))
	a.screens[screenHosts].(*hostsScreen).list.SetItems(
		[]list.Item{hostItem{h: host.Host{Name: "one", Hostname: "1.2.3.4"}}})
	press(t, a, kRune('/'))
	press(t, a, tea.KeyMsg{Type: tea.KeyEnter}) // accept the filter
	press(t, a, kEsc())
	if a.current != screenHosts {
		t.Fatalf("esc must clear the filter first, got %v", a.current)
	}
	press(t, a, kEsc())
	if a.current != screenHome {
		t.Fatalf("the second esc must go back, got %v", a.current)
	}
}

// q quits from any screen, not only from home.
func TestQQuitsAnywhere(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('h'))
	c1, c2 := press(t, a, kRune('q'))
	if !a.quitting {
		t.Fatal("q must quit from a sub screen")
	}
	if !isQuit(c1, c2) {
		t.Fatal("expected a tea.Quit command")
	}
}

// q inside a text input is typed, it does not quit.
func TestQIsTypedInInputs(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('c')) // quick connect input
	press(t, a, kRune('q'))
	if a.quitting {
		t.Fatal("q must be typed into the quick connect input")
	}
}

// ctrl+c force-quits even while a text input has focus.
func TestCtrlCQuitsFromTextInput(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('c'))
	c1, c2 := press(t, a, kCtrlC())
	if !a.quitting {
		t.Fatal("ctrl+c must quit while typing")
	}
	if !isQuit(c1, c2) {
		t.Fatal("expected a tea.Quit command")
	}
}

// ? toggles the global help overlay on list screens too.
func TestQuestionMarkTogglesHelp(t *testing.T) {
	a := newApp("test")
	press(t, a, kRune('h'))
	press(t, a, kRune('?'))
	if !a.helpOn {
		t.Fatal("? must open the help on the hosts screen")
	}
	press(t, a, kRune('?'))
	if a.helpOn {
		t.Fatal("? must close the help again")
	}
	// esc closes the overlay without leaving the screen.
	press(t, a, kRune('?'))
	press(t, a, kEsc())
	if a.helpOn {
		t.Fatal("esc must close the help overlay first")
	}
	if a.current != screenHosts {
		t.Fatalf("esc must stay on the screen while closing help, got %v", a.current)
	}
}

// quitting while an operation streams asks for a second press.
func TestQuitConfirmsWhileJobRuns(t *testing.T) {
	a := newApp("test")
	a.screens[screenLog].(*logScreen).running = true

	press(t, a, kRune('q'))
	if a.quitting {
		t.Fatal("the first q must only arm the confirmation")
	}
	if !a.quitArmed {
		t.Fatal("the first q must arm the confirmation")
	}
	press(t, a, kRune('q'))
	if !a.quitting {
		t.Fatal("the second q must quit")
	}

	// any other key disarms the confirmation again
	b := newApp("test")
	b.screens[screenLog].(*logScreen).running = true
	press(t, b, kRune('q'))
	press(t, b, kRune('h'))
	press(t, b, kRune('q'))
	if b.quitting {
		t.Fatal("a new q after another key must confirm again")
	}
}

func kCtrlAt() tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyCtrlAt} }

// feedNav runs a command and feeds only its navMsg into the app (the
// way the runtime would), without triggering the target screen's work.
func feedNav(t *testing.T, a *App, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		if _, isNav := msg.(navMsg); isNav {
			a.Update(msg)
		}
		return
	}
	for _, c := range batch {
		m := c()
		if _, isNav := m.(navMsg); isNav {
			a.Update(m)
		}
	}
}

// Three presses of Ctrl+ё (byte 0x00 → "ctrl+@") inside the window open
// the whole-network scan. The same byte is what a terminal sends for
// ctrl+2, so the first presses switch to window 2 instead of being
// swallowed — the third one still wins.
func TestTripleCtrlAtOpensWholeNetworkScan(t *testing.T) {
	a := newApp("test")

	pressAt := func() tea.Cmd {
		_, cmd := a.Update(kCtrlAt())
		return cmd
	}
	// The first presses only move to window 2 (byte 0x00 is also what a
	// terminal sends for ctrl+2); their command is the target screen's
	// onShow, so it is dropped instead of fed back.
	pressAt()
	pressAt()
	if a.current != screenHosts {
		t.Fatalf("byte 0x00 is also ctrl+2: two presses must land on window 2, current=%v", a.current)
	}
	feedNav(t, a, pressAt())
	if a.current != screenQuick {
		t.Fatalf("three presses must open the quick connect scan panel, current=%v", a.current)
	}
	if sc, ok := a.payload.(scan.Scope); !ok || sc != scan.ScopeAll {
		t.Fatalf("payload = %v, want scan.ScopeAll", a.payload)
	}
}

func TestTripleCtrlAtWindowExpires(t *testing.T) {
	a := newApp("test")
	_, _ = a.Update(kCtrlAt())
	_, _ = a.Update(kCtrlAt())
	// The second press is too old: the counter must restart.
	a.ctrlAt = time.Now().Add(-2 * triplePressWindow)
	_, cmd := a.Update(kCtrlAt())
	feedNav(t, a, cmd)
	if a.current != screenHosts {
		t.Fatalf("a stale third press must not navigate to the scan, current=%v", a.current)
	}
	if a.ctrlCount != 1 {
		t.Fatalf("ctrlCount = %d, want 1 after the window reset", a.ctrlCount)
	}
}
