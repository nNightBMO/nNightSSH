package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"nssh/internal/ops"
)

// logJob is a long operation executed on the log screen: fn reports
// progress through emit and the screen returns to origin when done.
type logJob struct {
	title  string
	fn     func(emit func(string)) error
	origin screenID
}

// logLinesMsg / logDoneMsg drive the log screen. They are forwarded to it
// by the App even when the user navigated away, so a running job keeps
// draining its channel.
type logLinesMsg struct{ line string }
type logDoneMsg struct{ err error }

type logScreen struct {
	job     *logJob
	lines   []string
	vp      viewport.Model
	stick   bool // follow the tail
	spin    spinner.Model
	running bool
	jobErr  error
	done    bool

	ch     chan string
	doneCh chan error
	width  int
	height int
}

func newLogScreen() *logScreen {
	sp := spinner.New()
	sp.Spinner = spinner.MiniDot
	sp.Style = lipgloss.NewStyle().Foreground(colorAccent)
	return &logScreen{spin: sp, stick: true}
}

func (s *logScreen) title() string {
	if s.job != nil {
		return "Log · " + s.job.title
	}
	return "Log"
}

func (s *logScreen) onShow(a *App) tea.Cmd {
	if job, ok := a.payload.(*logJob); ok && job != nil {
		if s.job != job || !s.running {
			return s.start(job, a)
		}
	}
	if s.running {
		return tea.Batch(s.readCmd(), s.spin.Tick)
	}
	return nil
}

func (s *logScreen) start(job *logJob, a *App) tea.Cmd {
	s.job = job
	s.lines = nil
	s.running = true
	s.done = false
	s.jobErr = nil
	s.stick = true
	s.ch = make(chan string, 1024)
	s.doneCh = make(chan error, 1)
	go func() {
		err := job.fn(func(str string) { s.ch <- str })
		close(s.ch)
		s.doneCh <- err
	}()
	return tea.Batch(s.readCmd(), s.spin.Tick, a.setStatus("running "+job.title, false))
}

func (s *logScreen) readCmd() tea.Cmd {
	ch, done := s.ch, s.doneCh
	return func() tea.Msg {
		line, ok := <-ch
		if !ok {
			return logDoneMsg{err: <-done}
		}
		return logLinesMsg{line: line}
	}
}

func (s *logScreen) setSize(a *App, w int) {
	s.width, s.height = w, a.height
	s.vp.Width = w - 2
	// The viewport fills the window body minus the status line, the
	// blank gap and the back hint (five lines of slack).
	s.vp.Height = a.bodyHeight() - 5
	if s.vp.Height < 3 {
		s.vp.Height = 3
	}
	s.refresh()
}

func (s *logScreen) refresh() {
	s.vp.SetContent(strings.Join(s.lines, "\n"))
	if s.stick {
		s.vp.GotoBottom()
	}
}

func (s *logScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.setSize(a, m.Width)
		return nil, true

	case logLinesMsg:
		s.lines = append(s.lines, m.line)
		s.refresh()
		if s.running {
			return s.readCmd(), true
		}
		return nil, true

	case logDoneMsg:
		s.running = false
		s.done = true
		s.jobErr = m.err
		s.refresh()
		if m.err != nil {
			return tea.Batch(a.setStatus(fmt.Sprintf("%s failed: %v", s.title(), m.err), true)), true
		}
		return tea.Batch(a.setStatus(s.title()+" finished", false)), true

	case spinner.TickMsg:
		if !s.running {
			return nil, true
		}
		var cmd tea.Cmd
		s.spin, cmd = s.spin.Update(msg)
		return cmd, true

	case tea.KeyMsg:
		switch m.String() {
		case "pgup", "up":
			s.stick = false
			s.vp.SetYOffset(s.vp.YOffset - 3)
			return nil, true
		case "pgdown", "down":
			s.vp.SetYOffset(s.vp.YOffset + 3)
			if s.vp.YOffset >= len(s.lines)-s.vp.Height {
				s.stick = true
				s.vp.GotoBottom()
			}
			return nil, true
		case "end":
			s.stick = true
			s.vp.GotoBottom()
			return nil, true
		case "enter":
			return navBack(), true // esc leaves the same way
		}
	}
	return nil, false
}

func (s *logScreen) view(a *App) string {
	var b strings.Builder
	status := styleDim.Render("starting…")
	switch {
	case s.running:
		status = styleStatus.Render(s.spin.View() + " running — output streams here")
	case s.done && s.jobErr != nil:
		status = styleErr.Render("✗ " + s.title() + ": " + s.jobErr.Error())
	case s.done:
		status = styleOK.Render("✓ " + s.title() + " finished")
	}
	b.WriteString(status + "\n\n")
	b.WriteString(s.vp.View())
	if s.job != nil && !s.running && s.done {
		b.WriteString("\n\n" + styleDim.Render("enter/esc=back to "+screenName(s.job.origin)))
	} else if s.running {
		b.WriteString("\n\n" + styleDim.Render("enter/esc=leave (job keeps running)"))
	}
	return b.String()
}

func (s *logScreen) helpLines() [][2]string {
	return [][2]string{
		{"↑/↓ pgup/pgdn", "scroll output"},
		{"end", "jump to latest"},
		{"enter/esc", "back (job keeps running)"},
	}
}

// screenName gives a human name for the origin hint.
func screenName(id screenID) string {
	switch id {
	case screenHome:
		return "home"
	case screenHosts:
		return "hosts"
	case screenSnippets:
		return "snippets"
	case screenKeys:
		return "keys"
	case screenHistory:
		return "history"
	default:
		return "previous screen"
	}
}

// newExecJob wraps a streaming operation into a log job.
func newExecJob(title string, origin screenID, fn func(emit func(string)) error) *logJob {
	return &logJob{title: title, fn: fn, origin: origin}
}

// newRunJob builds a job that runs one remote command on a target.
func newRunJob(title, target, command string, origin screenID) *logJob {
	return &logJob{
		title:  title,
		origin: origin,
		fn: func(emit func(string)) error {
			return ops.Exec(target, command, emit)
		},
	}
}
