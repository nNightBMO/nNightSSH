// Package session implements live SSH sessions for the TUI panes using
// golang.org/x/crypto/ssh and the vt10x terminal emulator. The Go client is
// used only inside the Sessions screen; all other operations keep using the
// system OpenSSH binary.
package session

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hinshun/vt10x"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	sshutil "nssh/internal/ssh"
)

// DialTimeout bounds the TCP connect and SSH handshake.
const DialTimeout = 15 * time.Second

// Params fully describe one connection: effective host, auth and policy.
type Params struct {
	Name         string // display name (inventory alias or target)
	Hostname     string
	User         string
	Port         int
	Identity     string // explicit identity file, "" = defaults + agent
	Passphrase   string // passphrase for encrypted Identity, "" = none
	Jump         *Params
	KnownHostsFP string // expected host key fingerprint, "" = any

	// Notify is called (non-blocking expectation) when pane output arrives.
	Notify func()
	// OnClose is called once when the remote session ends.
	OnClose func(err error)
}

// Session is one live SSH connection with its own vt10x terminal.
type Session struct {
	p      Params
	client *ssh.Client
	sess   *ssh.Session
	term   vt10x.Terminal
	stdin  io.WriteCloser

	cols, rows int
	mu         sync.Mutex
	closed     bool
	waitErr    error
	done       chan struct{}
	sb         *scrollback
	cleanup    []func()
}

// New dials the host, requests a pty and starts the remote shell. The
// returned session is ready for Write/Render immediately.
func New(p Params, cols, rows int) (*Session, error) {
	if p.Hostname == "" {
		return nil, errors.New("empty hostname")
	}
	if p.Port == 0 {
		p.Port = 22
	}
	if p.User == "" {
		u, err := currentUsername()
		if err != nil {
			return nil, err
		}
		p.User = u
	}
	if cols < 1 {
		cols = 80
	}
	if rows < 1 {
		rows = 24
	}

	client, cleanup, err := dialClient(p)
	if err != nil {
		return nil, err
	}

	sess, err := client.NewSession()
	if err != nil {
		for _, fn := range cleanup {
			fn()
		}
		return nil, fmt.Errorf("open session on %s: %w", p.Name, err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		sess.Close()
		for _, fn := range cleanup {
			fn()
		}
		return nil, fmt.Errorf("request pty on %s: %w", p.Name, err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		for _, fn := range cleanup {
			fn()
		}
		return nil, fmt.Errorf("stdin pipe on %s: %w", p.Name, err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		for _, fn := range cleanup {
			fn()
		}
		return nil, fmt.Errorf("stdout pipe on %s: %w", p.Name, err)
	}
	if err := sess.Shell(); err != nil {
		sess.Close()
		for _, fn := range cleanup {
			fn()
		}
		return nil, fmt.Errorf("start shell on %s: %w", p.Name, err)
	}

	s := &Session{
		p:      p,
		client: client,
		sess:   sess,
		term:   vt10x.New(vt10x.WithSize(cols, rows)),
		stdin:  stdin,
		cols:   cols,
		rows:   rows,
		done:   make(chan struct{}),
		sb:     newScrollback(500),
	}
	s.cleanup = append(cleanup, func() { sess.Close(); client.Close() })

	// Output pump: feed the terminal emulator and the scrollback, then
	// notify the TUI (coalesced, never blocks the pump).
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				s.term.Write(buf[:n])
				s.sb.feed(buf[:n])
				if p.Notify != nil {
					p.Notify()
				}
			}
			if err != nil {
				break
			}
		}
	}()
	// Exit watcher.
	go func() {
		werr := sess.Wait()
		s.mu.Lock()
		s.waitErr = werr
		s.closed = true
		s.mu.Unlock()
		close(s.done)
		if p.Notify != nil {
			p.Notify()
		}
		if p.OnClose != nil {
			p.OnClose(werr)
		}
	}()
	return s, nil
}

// Write sends raw terminal input to the remote shell.
func (s *Session) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errors.New("session closed")
	}
	return s.stdin.Write(p)
}

// Resize resizes the local emulator and notifies the remote pty.
func (s *Session) Resize(cols, rows int) {
	if cols < 1 || rows < 1 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || (cols == s.cols && rows == s.rows) {
		return
	}
	s.cols, s.rows = cols, rows
	s.term.Resize(cols, rows)
	_ = s.sess.WindowChange(rows, cols)
}

// Closed reports whether the remote session has ended.
func (s *Session) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// ExitError returns the error from session exit (nil for a clean exit).
func (s *Session) ExitError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waitErr
}

// Done is closed when the remote session ends.
func (s *Session) Done() <-chan struct{} { return s.done }

// AppCursor reports whether the remote application set DECCKM
// (application cursor keys), which changes arrow-key encoding.
func (s *Session) AppCursor() bool {
	s.term.Lock()
	defer s.term.Unlock()
	return s.term.Mode()&vt10x.ModeAppCursor != 0
}

// ScrollbackLen returns how many history lines are available.
func (s *Session) ScrollbackLen() int { return s.sb.len() }

// Render draws the pane content: the live terminal grid, or the scrollback
// tail when scrollOff > 0. Every returned line is exactly w cells wide.
func (s *Session) Render(w, h, scrollOff int) []string {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if scrollOff > 0 {
		return s.sb.view(w, h, scrollOff)
	}

	s.term.Lock()
	defer s.term.Unlock()

	cols, rows := s.term.Size()
	cursor := s.term.Cursor()
	showCursor := s.term.CursorVisible()

	out := make([]string, 0, h)
	for y := 0; y < h; y++ {
		if y >= rows {
			out = append(out, strings.Repeat(" ", w))
			continue
		}
		var b strings.Builder
		style := ""
		x := 0
		for x < w {
			if x >= cols {
				break
			}
			g := s.term.Cell(x, y)
			ch := g.Char
			if ch == 0 {
				ch = ' '
			}
			rev := g.Mode&1 != 0 // attrReverse
			if showCursor && cursor.X == x && cursor.Y == y {
				rev = true
			}
			seq := sgr(g.FG, g.BG, g.Mode, rev)
			if seq != style {
				b.WriteString("\x1b[0m")
				b.WriteString(seq)
				style = seq
			}
			b.WriteRune(ch)
			width := runeWidth(ch)
			if width == 2 && x+1 < cols {
				// Wide glyph: skip its continuation cell.
				x++
			}
			x++
		}
		b.WriteString("\x1b[0m")
		if pad := w - visibleWidth(b.String()); pad > 0 {
			b.WriteString(strings.Repeat(" ", pad))
		}
		out = append(out, b.String())
	}
	return out
}

// Close terminates the session and releases all resources.
func (s *Session) Close() {
	s.mu.Lock()
	already := s.closed
	s.closed = true
	s.mu.Unlock()
	for _, fn := range s.cleanup {
		fn()
	}
	if !already {
		<-s.done
	}
}

// dialClient establishes the SSH client connection, following ProxyJump
// chains through intermediate Go clients. Returns cleanup funcs (agent
// sockets, jump clients, the client itself).
func dialClient(p Params) (*ssh.Client, []func(), error) {
	var cleanup []func()
	cfg, agentConn, err := clientConfig(p)
	if err != nil {
		return nil, nil, err
	}
	if agentConn != nil {
		cleanup = append(cleanup, func() { agentConn.Close() })
	}

	addr := net.JoinHostPort(p.Hostname, strconv.Itoa(p.Port))
	var conn net.Conn
	if p.Jump != nil {
		jumpClient, jumpCleanup, err := dialClient(*p.Jump)
		if err != nil {
			for _, fn := range cleanup {
				fn()
			}
			return nil, nil, fmt.Errorf("proxy jump via %s: %w", p.Jump.Name, err)
		}
		cleanup = append(cleanup, jumpCleanup...)
		cleanup = append(cleanup, func() { jumpClient.Close() })
		conn, err = jumpClient.Dial("tcp", addr)
		if err != nil {
			for _, fn := range cleanup {
				fn()
			}
			return nil, nil, fmt.Errorf("dial %s through jump %s: %w", addr, p.Jump.Name, err)
		}
	} else {
		d := net.Dialer{Timeout: DialTimeout}
		conn, err = d.Dial("tcp", addr)
		if err != nil {
			for _, fn := range cleanup {
				fn()
			}
			return nil, nil, fmt.Errorf("connect to %s: %w", addr, err)
		}
	}
	_ = conn.SetDeadline(time.Now().Add(DialTimeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		for _, fn := range cleanup {
			fn()
		}
		return nil, nil, handshakeError(p, err)
	}
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(c, chans, reqs)
	return client, cleanup, nil
}

// handshakeError turns low-level auth/hostkey failures into actionable text.
func handshakeError(p Params, err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "no supported methods"):
		return fmt.Errorf("cannot authenticate to %s: no usable auth method — "+
			"load a key into ssh-agent (nssh key add <path>) or open it with system ssh", p.Name)
	case strings.Contains(msg, "unable to authenticate"):
		return fmt.Errorf("authentication to %s failed — check the identity file and agent "+
			"(nssh key list), or open it with system ssh", p.Name)
	case strings.Contains(msg, "host key"):
		return fmt.Errorf("host key verification failed for %s: %w", p.Name, err)
	}
	return fmt.Errorf("connect to %s: %w", p.Name, err)
}

// clientConfig builds the ssh.ClientConfig: agent first, then identity
// files (explicit one plus the usual defaults), and the known_hosts policy.
func clientConfig(p Params) (*ssh.ClientConfig, net.Conn, error) {
	var methods []ssh.AuthMethod
	var agentConn net.Conn

	if a, conn := agentAuth(); a != nil {
		methods = append(methods, a)
		agentConn = conn
	}

	seen := map[string]bool{}
	var keyErr error
	addKey := func(path string) {
		path = sshutil.ExpandPath(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		if st, err := os.Stat(path); err != nil || st.IsDir() {
			return
		}
		m, err := keyAuth(path, p.Passphrase)
		if err != nil {
			if keyErr == nil {
				keyErr = err
			}
			return
		}
		methods = append(methods, m)
	}
	if p.Identity != "" {
		addKey(p.Identity)
	}
	home, _ := os.UserHomeDir()
	for _, name := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
		addKey(filepath.Join(home, ".ssh", name))
	}

	if len(methods) == 0 {
		if agentConn != nil {
			agentConn.Close()
			agentConn = nil
		}
		if keyErr != nil {
			return nil, nil, keyErr
		}
		return nil, nil, errors.New("no authentication available — no ssh-agent and no " +
			"identity files found (generate one: nssh key gen)")
	}

	hk, err := hostKeyCallback(p)
	if err != nil {
		if agentConn != nil {
			agentConn.Close()
		}
		return nil, nil, err
	}
	cfg := &ssh.ClientConfig{
		User:            p.User,
		Auth:            methods,
		HostKeyCallback: hk,
		Timeout:         DialTimeout,
	}
	return cfg, agentConn, nil
}

// agentAuth returns an auth method backed by ssh-agent, or nil when the
// agent is not reachable.
func agentAuth() (ssh.AuthMethod, net.Conn) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, nil
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return nil, nil
	}
	return ssh.PublicKeysCallback(agent.NewClient(conn).Signers), conn
}

// keyAuth parses a private key file into an auth method. An encrypted key
// is unlocked with the supplied passphrase when one is given.
func keyAuth(path, passphrase string) (ssh.AuthMethod, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read key %s: %w", path, err)
	}
	key, err := ssh.ParsePrivateKey(data)
	if err != nil {
		var pe *ssh.PassphraseMissingError
		if errors.As(err, &pe) {
			if passphrase != "" {
				k2, perr := ssh.ParsePrivateKeyWithPassphrase(data, []byte(passphrase))
				if perr != nil {
					return nil, fmt.Errorf("wrong passphrase for key %s — try again", path)
				}
				return ssh.PublicKeys(k2), nil
			}
			return nil, fmt.Errorf("key %s is encrypted — load it into ssh-agent first "+
				"(nssh key add %s)", path, path)
		}
		return nil, fmt.Errorf("parse key %s: %w", path, err)
	}
	return ssh.PublicKeys(key), nil
}

// KeyNeedsPassphrase reports whether the private key file at path is
// encrypted (used by the TUI to prompt before dialing).
func KeyNeedsPassphrase(path string) bool {
	path = sshutil.ExpandPath(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	_, err = ssh.ParsePrivateKey(data)
	var pe *ssh.PassphraseMissingError
	return errors.As(err, &pe)
}

// hostKeyCallback verifies against ~/.ssh/known_hosts (CRLF-safe on read),
// pins the inventory fingerprint when set, and accepts new hosts the same
// way StrictHostKeyChecking=accept-new does for the CLI.
func hostKeyCallback(p Params) (ssh.HostKeyCallback, error) {
	path, err := sshutil.KnownHostsPath()
	if err != nil {
		return nil, err
	}
	if err := ensureFile(path); err != nil {
		return nil, err
	}
	base, err := knownhosts.New(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var cb ssh.HostKeyCallback = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if p.KnownHostsFP != "" && normalizeFP(p.KnownHostsFP) != normalizeFP(fp) {
			return fmt.Errorf("host key for %s does not match the pinned fingerprint %s "+
				"(got %s) — possible MITM, inspect: nssh key known", p.Name, p.KnownHostsFP, fp)
		}
		err := base(hostname, remote, key)
		if err == nil {
			return nil
		}
		var ke *knownhosts.KeyError
		if !errors.As(err, &ke) {
			return err
		}
		if len(ke.Want) == 0 {
			// Unknown host: accept and remember, like accept-new.
			if aerr := appendKnownHost(path, hostname, key); aerr != nil {
				return fmt.Errorf("host key for %s is unknown and could not be saved: %w",
					p.Name, aerr)
			}
			return nil
		}
		return fmt.Errorf("HOST KEY CHANGED for %s (%s) — possible MITM attack; "+
			"if this is expected run: ssh-keygen -R %s", p.Name, fp, hostname)
	}
	return cb, nil
}

func normalizeFP(fp string) string {
	return strings.TrimSpace(strings.TrimPrefix(fp, "SHA256:"))
}

func appendKnownHost(path, hostname string, key ssh.PublicKey) error {
	line := knownhosts.Line([]string{hostname}, key) + "\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(line)
	return err
}

func ensureFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func currentUsername() (string, error) {
	if u := os.Getenv("USER"); u != "" {
		return u, nil
	}
	if u := os.Getenv("USERNAME"); u != "" {
		return u, nil
	}
	return "", errors.New("cannot determine current username — set the user explicitly")
}

// runeWidth returns the display width of a rune (wide CJK glyphs count 2).
func runeWidth(r rune) int {
	if r < 0x1100 {
		return 1
	}
	switch {
	case r >= 0x1100 && r <= 0x115f, // Hangul Jamo
		r >= 0x2e80 && r <= 0xa4cf,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1f64f,
		r >= 0x1f900 && r <= 0x1f9ff:
		return 2
	}
	return 1
}

// visibleWidth sums the display width of a rendered string, skipping ANSI.
func visibleWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i += ansiLen(s[i:])
			continue
		}
		r, size := decodeRune(s[i:])
		w += runeWidth(r)
		i += size
	}
	return w
}

// ansiLen returns the byte length of the escape sequence at s[0].
func ansiLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		i := 2
		for i < len(s) && !(s[i] >= 0x40 && s[i] <= 0x7e) {
			i++
		}
		if i < len(s) {
			i++
		}
		return i
	case ']':
		for i := 2; i < len(s); i++ {
			if s[i] == 7 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	case '(', ')', '#':
		if len(s) >= 3 {
			return 3
		}
		return len(s)
	default:
		return 2
	}
}

func decodeRune(s string) (rune, int) {
	for i, r := range s {
		if i == 0 {
			continue
		}
		return r, i
	}
	return rune(s[0]), 1
}

// sgr builds the SGR sequence for a cell's colors and attributes.
func sgr(fg, bg vt10x.Color, mode int16, reverse bool) string {
	var parts []string
	if mode&4 != 0 { // attrBold
		parts = append(parts, "1")
	}
	if mode&16 != 0 { // attrItalic
		parts = append(parts, "3")
	}
	if mode&2 != 0 { // attrUnderline
		parts = append(parts, "4")
	}
	if mode&32 != 0 { // attrBlink
		parts = append(parts, "5")
	}
	if reverse || mode&1 != 0 { // attrReverse
		parts = append(parts, "7")
	}
	parts = append(parts, colorSeq(fg, false)...)
	parts = append(parts, colorSeq(bg, true)...)
	if len(parts) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(parts, ";") + "m"
}

// colorSeq maps a vt10x color to SGR parameters.
func colorSeq(c vt10x.Color, bg bool) []string {
	base := 30
	if bg {
		base = 40
	}
	switch {
	case c == vt10x.DefaultFG || c == vt10x.DefaultBG:
		return []string{strconv.Itoa(base + 9)} // default fg/bg
	case c < 8:
		return []string{strconv.Itoa(base + int(c))}
	case c < 16:
		return []string{strconv.Itoa(base + 60 + int(c) - 8)} // bright
	case c < 256:
		if bg {
			return []string{"48", "5", strconv.Itoa(int(c))}
		}
		return []string{"38", "5", strconv.Itoa(int(c))}
	default:
		return nil // truecolor overrides are rare; skip
	}
}

// StripANSI removes escape sequences from a string (scrollback display).
func StripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i += ansiLen(s[i:])
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
