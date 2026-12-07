package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// TestSplitLayoutCompose verifies that two panes are tiled side by side
// (not stacked or overlapping) and that compose splices both boxes into
// the same rows.
func TestSplitLayoutCompose(t *testing.T) {
	s := newSessionsScreen()
	p1 := &sPane{id: 1, name: "e2e", connecting: true}
	p2 := &sPane{id: 2, name: "e2e", connecting: true}
	s.panes[1] = p1
	s.panes[2] = p2

	s.splitInto(p1)
	s.splitInto(p2)
	s.layout(0, 0, 120, 35)

	leaves := s.leafTiles()
	if len(leaves) != 2 {
		t.Fatalf("want 2 leaves, got %d", len(leaves))
	}
	r1, r2 := leaves[0].rect, leaves[1].rect
	if r1.x == r2.x && r1.y == r2.y && r1.w == r2.w {
		t.Fatalf("panes overlap: %+v vs %+v", r1, r2)
	}
	if r1.x+r1.w != r2.x && r2.x+r2.w != r1.x {
		t.Fatalf("panes not adjacent horizontally: %+v vs %+v", r1, r2)
	}
	if r1.w != 60 || r2.w != 60 {
		t.Fatalf("want 60/60 split, got %d/%d", r1.w, r2.w)
	}

	out := s.compose(120, 35)
	lines := strings.Split(out, "\n")
	if len(lines) != 35 {
		t.Fatalf("want 35 lines, got %d", len(lines))
	}
	// Row 0 must contain two box tops: one starting at col 0, one at col 60.
	top := StripPlain(lines[0])
	if !strings.HasPrefix(top, "╭─") {
		t.Fatalf("row 0 does not start with a box top: %q", top)
	}
	if strings.Index(top[1:], "╭─") < 0 {
		t.Fatalf("row 0 has no second box top: %q", top)
	}
	for i, ln := range lines {
		if w := ansi.StringWidth(ln); w != 120 {
			t.Fatalf("line %d width %d != 120: %q", i, w, StripPlain(ln))
		}
	}
}
