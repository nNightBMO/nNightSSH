package session

import (
	"strings"
	"sync"
)

// scrollback keeps the last N plain-text lines of pane output so the user
// can scroll back with shift+up/down. ANSI sequences are stripped: this is
// a convenience history, not a second terminal grid.
type scrollback struct {
	mu      sync.Mutex
	lines   []string
	max     int
	partial []byte
}

func newScrollback(max int) *scrollback {
	return &scrollback{max: max}
}

// feed consumes raw output, splitting it into completed lines.
func (s *scrollback) feed(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.partial = append(s.partial, p...)
	for {
		i := indexByte(s.partial, '\n')
		if i < 0 {
			break
		}
		line := string(s.partial[:i])
		s.partial = s.partial[i+1:]
		s.push(line)
	}
	// Bound partial memory (a program that never emits \n).
	if len(s.partial) > 64*1024 {
		s.push(string(s.partial))
		s.partial = nil
	}
}

func (s *scrollback) push(line string) {
	line = strings.TrimRight(StripANSI(line), "\r")
	s.lines = append(s.lines, line)
	if len(s.lines) > s.max {
		s.lines = s.lines[len(s.lines)-s.max:]
	}
}

func (s *scrollback) len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.lines)
}

// view renders the scrollback tail for a pane of w x h cells, scrolled up
// by off lines (off >= 1). Every line is padded to exactly w cells.
func (s *scrollback) view(w, h, off int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if off < 1 {
		off = 1
	}
	end := len(s.lines) - off + 1
	if end > len(s.lines) {
		end = len(s.lines)
	}
	if end < 0 {
		end = 0
	}
	start := end - h
	if start < 0 {
		start = 0
	}
	out := make([]string, 0, h)
	for _, ln := range s.lines[start:end] {
		out = append(out, padLine(ln, w))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return out
}

func padLine(s string, w int) string {
	if vw := visibleWidth(s); vw > w {
		// Truncate by display width.
		var b strings.Builder
		cw := 0
		for i := 0; i < len(s); {
			if s[i] == 0x1b {
				n := ansiLen(s[i:])
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
			r, size := decodeRune(s[i:])
			rw := runeWidth(r)
			if cw+rw > w {
				break
			}
			b.WriteString(s[i : i+size])
			cw += rw
			i += size
		}
		b.WriteString("\x1b[0m")
		s = b.String()
	}
	if pad := w - visibleWidth(s); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}
