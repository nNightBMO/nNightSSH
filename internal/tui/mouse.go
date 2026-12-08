package tui

import (
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
)

// Geometry of a screen body: the App draws the header on line 0, the
// tab bar on line 1 and a separator on line 2, so the body of the
// current window starts on line 3 (chromeTop). Every mouse handler
// converts with bodyRow first.
func bodyRow(m tea.MouseMsg) int { return m.Y - chromeTop }

// Geometry of a bubbles list inside a screen body: the title bar (its own
// line plus the bottom padding of Styles.TitleBar) and the status bar take
// the first four lines, and every row of the default delegate is
// Height(2) + Spacing(1) = 3 lines tall.
const (
	listFirstLine = 4 // 2 (title bar) + 2 (status bar)
	listStride    = 3 // delegate height + spacing
)

// listRowAt maps a body row to the index of the visible list item on it
// (the index is what list.Select takes). Rows in the padding between two
// items, rows below the page and rows outside the list hit nothing.
func listRowAt(l *list.Model, row int) (int, bool) {
	local := row - listFirstLine
	if local < 0 || local%listStride != 0 {
		return 0, false
	}
	per := l.Paginator.PerPage
	if per < 1 {
		return 0, false
	}
	off := local / listStride
	if off >= per {
		return 0, false // below the last item of this page
	}
	global := l.Paginator.Page*per + off
	if global < 0 || global >= len(l.VisibleItems()) {
		return 0, false
	}
	return global, true
}

// listClick selects the list item under the cursor and reports whether
// this was a double click on that row (screens activate on the second
// click, exactly like "enter"). While the user is typing a filter the
// list geometry is different, so clicks are ignored then.
func listClick(l *list.Model, a *App, m tea.MouseMsg) (hit, double bool) {
	if l.FilterState() == list.Filtering {
		return false, false
	}
	row := bodyRow(m)
	idx, ok := listRowAt(l, row)
	if !ok {
		return false, false
	}
	l.Select(idx)
	return true, a.clickRow(row)
}
