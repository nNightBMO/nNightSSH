package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"nssh/internal/host"
	"nssh/internal/ops"
	"nssh/internal/session"
)

// sessEventKind distinguishes pane lifecycle events on the event channel.
type sessEventKind int

const (
	sessReady sessEventKind = iota
	sessClosed
)

type sessEvent struct {
	kind sessEventKind
	id   int
	sess *session.Session
	err  error
}

// sessOutputMsg: pane output arrived (coalesced through a cap-1 channel).
type sessOutputMsg struct{}

// sessEventMsg: pane became ready or closed.
type sessEventMsg struct{ ev sessEvent }

type rect struct{ x, y, w, h int }

// sPane is one live (or connecting) SSH session.
type sPane struct {
	id         int
	name       string
	spec       ops.Spec
	start      time.Time
	sess       *session.Session
	connecting bool
	cancelled  bool
	err        error
	scrollOff  int
}

func (p *sPane) statusMark() string {
	switch {
	case p.connecting:
		return styleDim.Render("○ connecting")
	case p.err != nil:
		return styleErr.Render("✗ error")
	case p.sess == nil:
		return styleDim.Render("○ idle")
	case p.sess.Closed():
		return styleDim.Render("○ ended")
	}
	return styleOK.Render("● live")
}

// sTile is a node of the split tree: a leaf holds a pane, an internal node
// divides its rect between two children (vertical = side by side).
type sTile struct {
	pane     *sPane
	vertical bool
	kids     [2]*sTile
	parent   *sTile
	rect     rect
}

func (t *sTile) leaf() bool { return t.pane != nil }

// sessMode distinguishes browsing from the new-pane picker and the
// passphrase prompt.
type sessMode int

const (
	sessBrowse sessMode = iota
	sessPick
	sessPass
)

// sessionsScreen hosts tiled live SSH sessions (x/crypto/ssh + vt10x).
type sessionsScreen struct {
	root   *sTile
	focus  *sTile
	panes  map[int]*sPane
	nextID int

	mode    sessMode
	pick    textinput.Model
	pass    textinput.Model
	pending *ops.Spec // resolved spec waiting for a passphrase
	items   []host.Host
	sel     int

	sigCh chan struct{} // cap 1: output arrived
	evCh  chan sessEvent
	armed bool

	confirmQuit bool
	width       int
	height      int
}

func newSessionsScreen() *sessionsScreen {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "host name or user@host[:port]"
	ti.CharLimit = 256
	pi := textinput.New()
	pi.Prompt = ""
	pi.Placeholder = "passphrase"
	pi.EchoMode = textinput.EchoPassword
	pi.EchoCharacter = '•'
	pi.CharLimit = 512
	return &sessionsScreen{
		panes:  map[int]*sPane{},
		nextID: 1,
		mode:   sessBrowse,
		pick:   ti,
		pass:   pi,
		sigCh:  make(chan struct{}, 1),
		evCh:   make(chan sessEvent, 16),
	}
}

func (s *sessionsScreen) title() string { return "Sessions" }

func (s *sessionsScreen) onShow(a *App) tea.Cmd {
	return s.arm()
}

// arm starts the event-wait command unless one is already in flight. The
// App forwards sessOutputMsg/sessEventMsg to this screen always, so the
// chain never breaks while the user is on another screen.
func (s *sessionsScreen) arm() tea.Cmd {
	if s.armed {
		return nil
	}
	s.armed = true
	sig, ev := s.sigCh, s.evCh
	return func() tea.Msg {
		select {
		case <-sig:
			return sessOutputMsg{}
		case e := <-ev:
			return sessEventMsg{ev: e}
		}
	}
}

// notify is the session output callback (non-blocking, coalesced).
func (s *sessionsScreen) notify() {
	select {
	case s.sigCh <- struct{}{}:
	default:
	}
}

func (s *sessionsScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = m.Width, m.Height
		return nil, true

	case sessOutputMsg:
		s.armed = false
		return s.arm(), true

	case sessEventMsg:
		s.armed = false
		return s.handleEvent(a, m.ev), true

	case tea.KeyMsg:
		switch s.mode {
		case sessPick:
			return s.updatePick(a, m)
		case sessPass:
			return s.updatePass(a, m)
		default:
			return s.updateBrowse(a, m)
		}
	}
	return nil, false
}

func (s *sessionsScreen) handleEvent(a *App, ev sessEvent) tea.Cmd {
	p := s.panes[ev.id]
	switch ev.kind {
	case sessReady:
		if p == nil || p.cancelled {
			// Pane was closed while connecting: tear the session down.
			if ev.sess != nil {
				go ev.sess.Close()
			}
			return s.arm()
		}
		p.connecting = false
		if ev.err != nil {
			p.err = ev.err
			return tea.Batch(s.arm(), a.setStatus(p.name+": "+ev.err.Error(), true))
		}
		p.sess = ev.sess
		s.resizePane(p)
		return s.arm()
	case sessClosed:
		if p == nil {
			return s.arm()
		}
		p.connecting = false
		// Exit status is read from p.sess.ExitError() when rendering;
		// do not treat a non-zero remote exit as a pane error here.
		return tea.Batch(s.arm(), a.setStatus(p.name+": session ended", false))
	}
	return s.arm()
}

// --- browsing: focus, pane keys, forwarding -------------------------------

func (s *sessionsScreen) updateBrowse(a *App, m tea.KeyMsg) (tea.Cmd, bool) {
	key := m.String()

	// Pane-management keys are reserved; everything else goes to the
	// focused pane (including ctrl+c, esc, tab — the remote needs them).
	switch key {
	case "ctrl+n":
		return s.openPicker(a), true
	case "ctrl+w":
		return s.closeFocused(a), true
	case "ctrl+q":
		if len(s.panes) == 0 {
			return navBack(), true
		}
		if !s.confirmQuit {
			s.confirmQuit = true
			return a.setStatus("press ctrl+q again to close all sessions and leave", true), true
		}
		s.confirmQuit = false
		s.closeAll()
		return tea.Batch(a.setStatus("sessions closed", false), navBack()), true
	case "ctrl+left":
		return s.focusDir(-1, 0), true
	case "ctrl+right":
		return s.focusDir(1, 0), true
	case "ctrl+up":
		return s.focusDir(0, -1), true
	case "ctrl+down":
		return s.focusDir(0, 1), true
	case "shift+tab":
		return s.focusRelative(1), true
	case "shift+up":
		return s.scroll(1), true
	case "shift+down":
		return s.scroll(-1), true
	case "enter":
		// Fallback for a failed pane: open the host with the system ssh
		// binary (handles auth methods the Go client does not).
		if t := s.focus; t != nil && t.pane != nil &&
			t.pane.err != nil && t.pane.sess == nil {
			return s.fallbackSSH(a, t.pane), true
		}
	}
	if len(s.panes) == 0 {
		// No sessions: fall through to global bindings (esc, ?, q...).
		return nil, false
	}
	// A pane without a live stream (still connecting, or failed) must
	// not swallow the global keys — the user always needs esc/q/? out.
	if !s.livePaneFocused() {
		return nil, false
	}
	// Sessions are running: every other key belongs to the remote shell.
	return s.sendKeys(m), true
}

// livePaneFocused reports whether the focused pane has a live session —
// only then does it own the keyboard (the App asks the same question
// before handing a key to the global bindings).
func (s *sessionsScreen) livePaneFocused() bool {
	t := s.focus
	return t != nil && t.pane != nil && t.pane.sess != nil && !t.pane.sess.Closed()
}

// fallbackSSH runs the system ssh for an error pane's host with the
// terminal attached (tea.ExecProcess suspends the TUI).
func (s *sessionsScreen) fallbackSSH(a *App, p *sPane) tea.Cmd {
	request := p.spec.Name
	if request == "" {
		request = p.spec.Target
	}
	cmd, spec, err := ops.ShellCommand(request)
	if err != nil {
		return a.setStatus(err.Error(), true)
	}
	start := time.Now()
	return tea.ExecProcess(cmd, func(runErr error) tea.Msg {
		ops.RecordShell(spec, start, runErr)
		if runErr != nil {
			return statusMsg{text: "system ssh: " + runErr.Error(), err: true}
		}
		return statusMsg{text: "system ssh session finished", err: false}
	})
}

// sendKeys encodes a key event as terminal bytes for the focused pane.
func (s *sessionsScreen) sendKeys(m tea.KeyMsg) tea.Cmd {
	t := s.focus
	if t == nil || t.pane == nil || t.pane.sess == nil || t.pane.sess.Closed() {
		return nil
	}
	sess := t.pane.sess
	b := keyBytes(m, sess.AppCursor())
	if len(b) == 0 {
		return nil
	}
	go func() { _, _ = sess.Write(b) }()
	return nil
}

func (s *sessionsScreen) scroll(delta int) tea.Cmd {
	t := s.focus
	if t == nil || t.pane == nil {
		return nil
	}
	p := t.pane
	p.scrollOff += delta
	if p.scrollOff < 0 {
		p.scrollOff = 0
	}
	if p.sess != nil {
		if maxOff := p.sess.ScrollbackLen(); p.scrollOff > maxOff {
			p.scrollOff = maxOff
		}
	}
	return nil
}

func (s *sessionsScreen) focusRelative(step int) tea.Cmd {
	leaves := s.leafTiles()
	if len(leaves) < 2 || s.focus == nil {
		return nil
	}
	for i, t := range leaves {
		if t == s.focus {
			s.focus = leaves[(i+step+len(leaves))%len(leaves)]
			break
		}
	}
	return nil
}

// focusDir moves focus to the nearest pane in direction (dx, dy).
func (s *sessionsScreen) focusDir(dx, dy int) tea.Cmd {
	leaves := s.leafTiles()
	if len(leaves) < 2 || s.focus == nil {
		return nil
	}
	f := s.focus.rect
	fcx, fcy := f.x+f.w/2, f.y+f.h/2
	best := -1
	bestScore := 1 << 30
	for i, t := range leaves {
		if t == s.focus {
			continue
		}
		r := t.rect
		cx, cy := r.x+r.w/2, r.y+r.h/2
		primary := (cx-fcx)*dx + (cy-fcy)*dy
		if primary <= 0 {
			continue
		}
		secondary := abs((cx-fcx)*dy - (cy-fcy)*dx)
		score := primary*2 + secondary
		if score < bestScore {
			bestScore, best = score, i
		}
	}
	if best >= 0 {
		s.focus = leaves[best]
	}
	return nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// --- pane lifecycle -------------------------------------------------------

func (s *sessionsScreen) openPicker(a *App) tea.Cmd {
	hosts, err := host.Load()
	if err != nil {
		return a.setStatus(err.Error(), true)
	}
	s.items = hosts.Hosts
	s.mode = sessPick
	s.sel = 0
	s.pick.SetValue("")
	s.pick.Focus()
	return textinput.Blink
}

func (s *sessionsScreen) updatePick(a *App, m tea.KeyMsg) (tea.Cmd, bool) {
	switch m.String() {
	case "ctrl+c":
		return nil, false // global force quit (a live pane must not eat it)
	case "esc":
		s.mode = sessBrowse
		s.pick.Blur()
		return a.setStatus("cancelled", false), true
	case "up":
		if s.sel > 0 {
			s.sel--
		}
		return nil, true
	case "down":
		if s.sel < len(s.filtered())-1 {
			s.sel++
		}
		return nil, true
	case "enter":
		return s.submitPick(a), true
	}
	var cmd tea.Cmd
	s.pick, cmd = s.pick.Update(m)
	s.sel = 0
	return cmd, true
}

// onMouse routes a click: in the picker it focuses the filter line or
// selects a host (double click opens it), in the passphrase prompt it
// places the caret, and while browsing it focuses the pane under the
// cursor — clicking a terminal is how tmux-style focus follows the mouse.
func (s *sessionsScreen) onMouse(a *App, m tea.MouseMsg) (tea.Cmd, bool) {
	row := bodyRow(m)
	switch s.mode {
	case sessPass:
		if row == 2 { // title + blank above the "key: " line
			s.pass.Focus()
			s.pass.SetCursor(clickOffset(m.X, len("key: "), s.pass.Value()))
			return textinput.Blink, true
		}
		return nil, false

	case sessPick:
		if row == 2 { // the filter line
			s.pick.Focus()
			s.pick.SetCursor(clickOffset(m.X, 2, s.pick.Value()))
			return textinput.Blink, true
		}
		if row < 4 {
			return nil, false
		}
		idx := row - 4 // title, blank, filter, blank above the list
		maxItems := a.bodyHeight() - 6
		if maxItems < 1 {
			maxItems = 1
		}
		list := s.filtered()
		if idx < 0 || idx >= len(list) || idx >= maxItems {
			return nil, false
		}
		s.sel = idx
		if a.clickRow(row) { // double click opens the pane (enter)
			return s.submitPick(a), true
		}
		return nil, true
	}

	if s.root == nil {
		return nil, false
	}
	return nil, s.focusAt(m.X, row)
}

// focusAt focuses the leaf tile containing the body coordinate (x, y)
// and reports whether one was hit.
func (s *sessionsScreen) focusAt(x, y int) bool {
	for _, t := range s.leafTiles() {
		r := t.rect
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			s.focus = t
			return true
		}
	}
	return false
}

// updatePass handles the passphrase prompt for an encrypted identity.
func (s *sessionsScreen) updatePass(a *App, m tea.KeyMsg) (tea.Cmd, bool) {
	switch m.String() {
	case "ctrl+c":
		return nil, false // global force quit (a live pane must not eat it)
	case "esc":
		s.mode = sessBrowse
		s.pass.Blur()
		s.pending = nil
		return a.setStatus("cancelled", false), true
	case "enter":
		if s.pending == nil {
			s.mode = sessBrowse
			return nil, true
		}
		spec := *s.pending
		pass := s.pass.Value()
		s.pass.Blur()
		return s.startPane(a, spec, pass), true
	}
	var cmd tea.Cmd
	s.pass, cmd = s.pass.Update(m)
	return cmd, true
}

func (s *sessionsScreen) filtered() []host.Host {
	q := strings.ToLower(strings.TrimSpace(s.pick.Value()))
	if q == "" {
		return s.items
	}
	var out []host.Host
	for _, h := range s.items {
		if strings.Contains(strings.ToLower(h.Name), q) ||
			strings.Contains(strings.ToLower(h.Hostname), q) ||
			strings.Contains(strings.ToLower(h.User), q) {
			out = append(out, h)
		}
	}
	return out
}

// submitPick opens a new pane: the selected inventory host, or the typed
// string as a quick-connect target when nothing is selected.
func (s *sessionsScreen) submitPick(a *App) tea.Cmd {
	list := s.filtered()
	var request string
	if len(list) > 0 {
		if s.sel >= len(list) {
			s.sel = len(list) - 1
		}
		request = list[s.sel].Name
	} else {
		request = strings.TrimSpace(s.pick.Value())
	}
	if request == "" {
		return a.setStatus("type a host name or target first", true)
	}
	return s.openPane(a, request)
}

// openPane resolves the request and starts the pane (or the passphrase
// prompt when the identity file is encrypted).
func (s *sessionsScreen) openPane(a *App, request string) tea.Cmd {
	spec, err := ops.Resolve(request)
	if err != nil {
		return a.setStatus(err.Error(), true)
	}
	return s.startPane(a, spec, "")
}

// startPane splits the focused tile, computes the pane size synchronously
// (no tree reads from the connect goroutine) and dials in the background.
// An encrypted identity without a passphrase diverts to the prompt first.
func (s *sessionsScreen) startPane(a *App, spec ops.Spec, passphrase string) tea.Cmd {
	s.mode = sessBrowse
	s.pick.Blur()
	if passphrase == "" && spec.Identity != "" && session.KeyNeedsPassphrase(spec.Identity) {
		s.pending = &spec
		s.mode = sessPass
		s.pass.SetValue("")
		s.pass.Focus()
		return tea.Batch(textinput.Blink,
			a.setStatus("passphrase required for "+spec.Identity, false))
	}
	s.pending = nil

	name := spec.Name
	if name == "" {
		name = spec.Target
	}
	p := &sPane{
		id:         s.nextID,
		name:       name,
		spec:       spec,
		start:      time.Now(),
		connecting: true,
	}
	s.nextID++
	s.panes[p.id] = p
	s.splitInto(p)

	// Assign rects now so the connect goroutine never touches the tree.
	s.layout(0, 0, a.width, a.bodyHeight())
	cols, rows := 80, 24
	if t := s.tileOf(p); t != nil && t.rect.w > 4 && t.rect.h > 4 {
		cols, rows = t.rect.w-2, t.rect.h-2
	}
	return tea.Batch(
		a.setStatus("connecting to "+name+"…", false),
		s.connect(p, spec, passphrase, cols, rows),
	)
}

// connect dials in the background and reports through the event channel.
func (s *sessionsScreen) connect(p *sPane, spec ops.Spec, passphrase string, cols, rows int) tea.Cmd {
	params := buildParams(spec, p, s, passphrase)
	return func() tea.Msg {
		sess, err := session.New(params, cols, rows)
		s.evCh <- sessEvent{kind: sessReady, id: p.id, sess: sess, err: err}
		return nil
	}
}

// buildParams converts an ops.Spec into session.Params, resolving the
// ProxyJump chain (depth-limited) and pinning the inventory fingerprint.
func buildParams(spec ops.Spec, p *sPane, s *sessionsScreen, passphrase string) session.Params {
	params := session.Params{
		Name:       spec.Name,
		Hostname:   spec.Hostname,
		User:       spec.User,
		Port:       spec.Port,
		Identity:   spec.Identity,
		Passphrase: passphrase,
	}
	if params.Name == "" {
		params.Name = spec.Target
	}
	if spec.Name != "" {
		if h := findHost(spec.Name); h != nil {
			params.KnownHostsFP = h.KnownHostsFP
		}
	}
	if spec.Jump != "" {
		if jp, err := ops.Resolve(spec.Jump); err == nil && jp.Jump == "" {
			jpParams := session.Params{
				Name:     jp.Name,
				Hostname: jp.Hostname,
				User:     jp.User,
				Port:     jp.Port,
				Identity: jp.Identity,
			}
			if jpParams.Name == "" {
				jpParams.Name = jp.Target
			}
			params.Jump = &jpParams
		}
	}
	params.Notify = s.notify
	params.OnClose = func(err error) {
		// Record history directly (no TUI needed), then wake the screen.
		ops.RecordShell(spec, p.start, err)
		select {
		case s.evCh <- sessEvent{kind: sessClosed, id: p.id, err: err}:
		default:
		}
	}
	return params
}

func findHost(name string) *host.Host {
	store, err := host.Load()
	if err != nil {
		return nil
	}
	return store.Find(name)
}

func (s *sessionsScreen) closeFocused(a *App) tea.Cmd {
	t := s.focus
	if t == nil || t.pane == nil {
		return a.setStatus("no pane focused", true)
	}
	return s.closePane(a, t)
}

func (s *sessionsScreen) closePane(a *App, t *sTile) tea.Cmd {
	p := t.pane
	p.cancelled = true
	delete(s.panes, p.id)
	s.detach(t)
	if p.sess != nil {
		sess := p.sess
		go sess.Close()
	}
	return a.setStatus("closed "+p.name, false)
}

func (s *sessionsScreen) closeAll() {
	for id, p := range s.panes {
		p.cancelled = true
		if p.sess != nil {
			sess := p.sess
			go sess.Close()
		}
		delete(s.panes, id)
	}
	s.root, s.focus = nil, nil
}

// shutdown is called when the whole TUI exits.
func (s *sessionsScreen) shutdown() {
	s.closeAll()
}

// --- layout tree ----------------------------------------------------------

func (s *sessionsScreen) leafTiles() []*sTile {
	var out []*sTile
	var walk func(*sTile)
	walk = func(t *sTile) {
		if t == nil {
			return
		}
		if t.leaf() {
			out = append(out, t)
			return
		}
		walk(t.kids[0])
		walk(t.kids[1])
	}
	walk(s.root)
	return out
}

func (s *sessionsScreen) tileOf(p *sPane) *sTile {
	for _, t := range s.leafTiles() {
		if t.pane == p {
			return t
		}
	}
	return nil
}

// splitInto inserts a new pane, splitting the focused tile along its
// longer axis (side by side when wide, stacked when tall).
func (s *sessionsScreen) splitInto(p *sPane) {
	leaf := &sTile{pane: p}
	if s.root == nil {
		s.root = leaf
		s.focus = leaf
		return
	}
	target := s.focus
	if target == nil || !target.leaf() {
		target = s.leafTiles()[0]
	}
	vertical := target.rect.w >= target.rect.h
	if target.rect.w < 40 {
		vertical = false
	}
	if target.rect.h < 12 {
		vertical = true
	}
	inner := &sTile{vertical: vertical}
	inner.kids[0] = target
	inner.kids[1] = leaf
	inner.parent = target.parent
	// replace must run while target.parent still points at the grandparent.
	s.replace(target, inner)
	target.parent = inner
	leaf.parent = inner
	s.focus = leaf
}

// detach removes a leaf, collapsing its parent.
func (s *sessionsScreen) detach(leaf *sTile) {
	if leaf.parent == nil {
		s.root, s.focus = nil, nil
		return
	}
	p := leaf.parent
	sibling := p.kids[0]
	if sibling == leaf {
		sibling = p.kids[1]
	}
	sibling.parent = p.parent
	s.replace(p, sibling)
	leaves := s.leafTiles()
	s.focus = nil
	if len(leaves) > 0 {
		s.focus = leaves[0]
	}
}

// replace swaps old for new in the parent link (or at the root).
func (s *sessionsScreen) replace(old, new *sTile) {
	if old.parent == nil {
		s.root = new
		return
	}
	p := old.parent
	if p.kids[0] == old {
		p.kids[0] = new
	} else {
		p.kids[1] = new
	}
}

// layout assigns rects to every tile and resizes live sessions to the
// content box of their pane (border excluded).
func (s *sessionsScreen) layout(x, y, w, h int) {
	var walk func(*sTile, int, int, int, int)
	walk = func(t *sTile, x, y, w, h int) {
		if t == nil {
			return
		}
		t.rect = rect{x, y, w, h}
		if t.leaf() {
			s.resizePane(t.pane)
			return
		}
		if t.vertical {
			lw := w / 2
			if lw < 1 {
				lw = 1
			}
			walk(t.kids[0], x, y, lw, h)
			walk(t.kids[1], x+lw, y, w-lw, h)
		} else {
			lh := h / 2
			if lh < 1 {
				lh = 1
			}
			walk(t.kids[0], x, y, w, lh)
			walk(t.kids[1], x, y+lh, w, h-lh)
		}
	}
	walk(s.root, x, y, w, h)
}

func (s *sessionsScreen) resizePane(p *sPane) {
	if p == nil || p.sess == nil {
		return
	}
	t := s.tileOf(p)
	if t == nil {
		return
	}
	cw, ch := t.rect.w-2, t.rect.h-2
	if cw >= 1 && ch >= 1 {
		p.sess.Resize(cw, ch)
	}
}

// --- rendering ------------------------------------------------------------

func (s *sessionsScreen) view(a *App) string {
	bodyH := a.bodyHeight()
	switch s.mode {
	case sessPick:
		return s.viewPick(bodyH)
	case sessPass:
		return s.viewPass(bodyH)
	}
	if s.root == nil {
		return "\n  " + styleDim.Render("no sessions — press ") +
			styleKey.Render("ctrl+n") + styleDim.Render(" to open a pane") +
			styleDim.Render(" (several live ssh sessions in one window)") + "\n"
	}
	s.layout(0, 0, a.width, bodyH)
	return s.compose(a.width, bodyH)
}

// compose paints every tile onto a blank canvas of the body area. Tiles
// are spliced by display-cell position (never by byte index), because
// tile lines carry ANSI styling.
func (s *sessionsScreen) compose(w, bodyH int) string {
	if w < 1 {
		w = 1
	}
	type seg struct {
		x    int
		line string
	}
	rows := make([][]seg, bodyH)
	for _, t := range s.leafTiles() {
		lines := s.renderTile(t, t == s.focus)
		for i, ln := range lines {
			y := t.rect.y + i
			if y >= 0 && y < bodyH {
				rows[y] = append(rows[y], seg{x: t.rect.x, line: ln})
			}
		}
	}
	out := make([]string, bodyH)
	for y := 0; y < bodyH; y++ {
		segs := rows[y]
		sort.Slice(segs, func(i, j int) bool { return segs[i].x < segs[j].x })
		var b strings.Builder
		cursor := 0
		for _, sg := range segs {
			if sg.x > cursor {
				b.WriteString(strings.Repeat(" ", sg.x-cursor))
			}
			b.WriteString(sg.line)
			cursor = sg.x + lipgloss.Width(sg.line)
		}
		if cursor < w {
			b.WriteString(strings.Repeat(" ", w-cursor))
		}
		out[y] = b.String()
	}
	return strings.Join(out, "\n")
}

// renderTile draws one pane: bordered box with title, status and content.
// Every returned line is exactly rect.w display cells wide.
func (s *sessionsScreen) renderTile(t *sTile, focused bool) []string {
	r := t.rect
	if r.w < 4 || r.h < 3 {
		return []string{strings.Repeat(" ", max(1, r.w))}
	}
	p := t.pane
	border := colorBorder
	if focused {
		border = colorAccent
	}
	bs := lipgloss.NewStyle().Foreground(border)

	name := " " + p.name + " "
	status := p.statusMark()
	mid := styleValue.Render(name) + status + " "
	pad := r.w - 3 - lipgloss.Width(mid)
	if pad < 0 {
		pad = 0
	}
	top := bs.Render("╭─") + mid + bs.Render(strings.Repeat("─", pad)+"╮")
	bottom := bs.Render("╰" + strings.Repeat("─", r.w-2) + "╯")

	cw, ch := r.w-2, r.h-2
	var content []string
	switch {
	case p.connecting:
		content = centeredLines(cw, ch, styleDim.Render("connecting to "+p.name+"…"))
	case p.err != nil && p.sess == nil:
		content = centeredLines(cw, ch,
			styleErr.Render("✗ "+p.name),
			"",
			wrapPlain(p.err.Error(), cw),
			"",
			styleDim.Render("enter: open with system ssh"),
			styleDim.Render("ctrl+n new pane · ctrl+w close"))
	case p.sess != nil && p.sess.Closed() && p.scrollOff == 0:
		msg := "session ended"
		if exit := p.sess.ExitError(); exit != nil {
			msg = "session ended: " + exit.Error()
		}
		content = centeredLines(cw, ch, styleDim.Render(msg), "",
			styleDim.Render("ctrl+w closes this pane"))
	default:
		content = p.sess.Render(cw, ch, p.scrollOff)
	}
	for len(content) < ch {
		content = append(content, strings.Repeat(" ", cw))
	}
	content = content[:ch]

	side := bs.Render("│")
	lines := make([]string, 0, r.h)
	lines = append(lines, top)
	for _, ln := range content {
		lines = append(lines, side+ln+side)
	}
	lines = append(lines, bottom)
	// Exact width: normalize every line to r.w cells.
	for i, ln := range lines {
		if ansi.StringWidth(ln) > r.w {
			ln = ansi.Truncate(ln, r.w, "")
		}
		if pad := r.w - ansi.StringWidth(ln); pad > 0 {
			ln += strings.Repeat(" ", pad)
		}
		lines[i] = ln
	}
	return lines
}

// viewPass renders the passphrase prompt for an encrypted identity.
func (s *sessionsScreen) viewPass(bodyH int) string {
	var b strings.Builder
	b.WriteString(styleDim.Render("Encrypted identity — enter the passphrase to connect") + "\n\n")
	b.WriteString(styleValue.Render("key: ") + s.pass.View() + "\n\n")
	b.WriteString(styleDim.Render("enter=connect  esc=cancel"))
	return b.String()
}

func (s *sessionsScreen) viewPick(bodyH int) string {
	var b strings.Builder
	b.WriteString(styleDim.Render("New session — filter hosts, enter to open") + "\n\n")
	b.WriteString(styleSelected.Render("❯ ") + s.pick.View() + "\n\n")
	list := s.filtered()
	if len(list) == 0 {
		b.WriteString(styleDim.Render("no match — enter opens the typed value as a quick target") + "\n")
	}
	maxItems := bodyH - 6
	if maxItems < 1 {
		maxItems = 1
	}
	for i, h := range list {
		if i >= maxItems {
			break
		}
		cursor := "  "
		line := h.Name + "  " + styleDim.Render(h.Address())
		if i == s.sel {
			cursor = styleSelected.Render("❯ ")
			line = styleSelected.Render(h.Name) + "  " + styleDim.Render(h.Address())
		}
		b.WriteString(cursor + line + "\n")
	}
	b.WriteString("\n" + styleDim.Render("enter=open  ↑/↓=select  esc=cancel"))
	return b.String()
}

// rawTerminal makes live session panes own the terminal: keys are sent
// to the remote instead of the global bindings (tmux-style).
func (s *sessionsScreen) rawTerminal() bool { return len(s.panes) > 0 }

func (s *sessionsScreen) helpLines() [][2]string {
	return [][2]string{
		{"ctrl+n", "new pane (split)"}, {"ctrl+w", "close pane"},
		{"ctrl+arrows", "focus pane"}, {"shift+tab", "next pane"},
		{"shift+↑/↓", "scroll history"},
		{"ctrl+q", "close all and leave"},
		{"enter", "open error pane with system ssh"},
		{"esc", "send to remote / back"},
	}
}

// --- helpers --------------------------------------------------------------

// centeredLines centers text blocks in a cw x ch box.
func centeredLines(cw, ch int, rows ...string) []string {
	out := make([]string, 0, ch)
	for _, r := range rows {
		pad := (cw - ansi.StringWidth(r)) / 2
		if pad < 0 {
			pad = 0
		}
		out = append(out, strings.Repeat(" ", pad)+r)
	}
	for len(out) < ch {
		out = append(out, "")
	}
	return out[:ch]
}

// wrapPlain hard-wraps a plain string to w cells.
func wrapPlain(s string, w int) string {
	if w < 1 {
		return s
	}
	var out []string
	runes := []rune(s)
	for len(runes) > w {
		out = append(out, string(runes[:w]))
		runes = runes[w:]
	}
	return strings.Join(append(out, string(runes)), "\n")
}

// StripPlain removes ANSI for internal title math.
func StripPlain(s string) string { return session.StripANSI(s) }

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// keyBytes encodes a bubbletea key as terminal input bytes.
func keyBytes(m tea.KeyMsg, appCursor bool) []byte {
	arrow := func(n byte) []byte {
		if appCursor {
			return []byte{0x1b, 'O', n}
		}
		return []byte{0x1b, '[', n}
	}
	str := m.String()
	switch m.Type {
	case tea.KeyRunes:
		b := []byte(string(m.Runes))
		if m.Alt {
			return append([]byte{0x1b}, b...)
		}
		return b
	case tea.KeySpace:
		return []byte{' '}
	case tea.KeyEnter:
		return []byte{'\r'}
	case tea.KeyTab:
		return []byte{'\t'}
	case tea.KeyShiftTab:
		return []byte{0x1b, '[', 'Z'}
	case tea.KeyEsc:
		return []byte{0x1b}
	case tea.KeyBackspace:
		return []byte{0x7f}
	case tea.KeyUp:
		return arrow('A')
	case tea.KeyDown:
		return arrow('B')
	case tea.KeyRight:
		return arrow('C')
	case tea.KeyLeft:
		return arrow('D')
	case tea.KeyHome:
		return []byte{0x1b, '[', 'H'}
	case tea.KeyEnd:
		return []byte{0x1b, '[', 'F'}
	case tea.KeyPgUp:
		return []byte{0x1b, '[', '5', '~'}
	case tea.KeyPgDown:
		return []byte{0x1b, '[', '6', '~'}
	case tea.KeyDelete:
		return []byte{0x1b, '[', '3', '~'}
	case tea.KeyInsert:
		return []byte{0x1b, '[', '2', '~'}
	}
	// Named keys: f1..f12.
	if len(str) >= 2 && str[0] == 'f' {
		var n int
		if _, err := fmt.Sscanf(str[1:], "%d", &n); err == nil && n >= 1 && n <= 12 {
			switch {
			case n <= 4:
				return []byte{0x1b, 'O', byte('P' + n - 1)}
			default:
				return []byte{0x1b, '[', byte('0' + n/10), byte('0' + n%10), '~'}
			}
		}
	}
	// Control characters.
	if b, ok := ctrlByte(str); ok {
		return []byte{b}
	}
	return nil
}

// ctrlByte maps "ctrl+x" style names to control bytes.
func ctrlByte(s string) (byte, bool) {
	if !strings.HasPrefix(s, "ctrl+") {
		return 0, false
	}
	rest := s[5:]
	switch rest {
	case "@", "`", " ", "2":
		return 0, true
	case "[", "3":
		return 27, true
	case "\\", "4":
		return 28, true
	case "]", "5":
		return 29, true
	case "^", "6":
		return 30, true
	case "_", "7":
		return 31, true
	case "?", "8":
		return 127, true
	}
	if len(rest) == 1 {
		c := rest[0]
		if c >= 'a' && c <= 'z' {
			return c - 96, true
		}
		if c >= 'A' && c <= 'Z' {
			return c - 64, true
		}
	}
	return 0, false
}
