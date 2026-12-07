package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"nssh/internal/ssh"
)

type keyItem struct {
	info ssh.KeyInfo
}

func (i keyItem) Title() string {
	mark := styleDim.Render("○")
	if i.info.Loaded {
		mark = styleOK.Render("●")
	}
	return mark + " " + styleValue.Render(baseName(i.info.Path))
}

func (i keyItem) Description() string {
	parts := []string{styleDim.Render(i.info.Type)}
	if i.info.Fingerprint != "" {
		parts = append(parts, styleDim.Render(shortFP(i.info.Fingerprint)))
	}
	if i.info.Comment != "" {
		parts = append(parts, styleDim.Render(i.info.Comment))
	}
	return strings.Join(parts, "  ")
}

type keyMode int

const (
	keyBrowse keyMode = iota
	keyGenName
	keyImportPick
)

type keysScreen struct {
	items   []keyItem
	cursor  int
	mode    keyMode
	input   textinput.Model
	agent   string
	agentOK bool
	confirm string // pending delete target
	loaded  bool

	// Candidates for "import an existing key" (keyImportPick mode).
	cand       []string
	candCursor int
}

func newKeysScreen() *keysScreen {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "key name suffix (empty = default id_ed25519)"
	ti.CharLimit = 64
	return &keysScreen{input: ti}
}

func (s *keysScreen) title() string {
	switch s.mode {
	case keyGenName:
		return "Keys · generate"
	case keyImportPick:
		return "Keys · import"
	}
	return "Keys"
}

func (s *keysScreen) onShow(a *App) tea.Cmd {
	return s.load()
}

func (s *keysScreen) load() tea.Cmd {
	return func() tea.Msg {
		keys, err := ssh.KeyList()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		items := make([]keyItem, 0, len(keys))
		for _, k := range keys {
			items = append(items, keyItem{info: k})
		}
		msg := keysLoadedMsg{items: items}
		// Fold agent status into the same load.
		switch agent, aerr := ssh.AgentStatus(); {
		case aerr != nil:
			msg.agent = aerr.Error()
			msg.agentOK = false
		case len(agent) == 0:
			msg.agent = "running, no keys loaded"
			msg.agentOK = true
		default:
			msg.agent = fmt.Sprintf("running, %d key(s) loaded", len(agent))
			msg.agentOK = true
		}
		return msg
	}
}

type keysLoadedMsg struct {
	items   []keyItem
	agent   string
	agentOK bool
}

// importCandidatesMsg carries the keys found under the home directory
// that are not in the inventory yet.
type importCandidatesMsg struct {
	paths []string
}

// keyImportedMsg reports a successful import.
type keyImportedMsg struct {
	info ssh.KeyInfo
}

func (s *keysScreen) update(a *App, msg tea.Msg) (tea.Cmd, bool) {
	switch m := msg.(type) {
	case importCandidatesMsg:
		s.cand = m.paths
		s.candCursor = 0
		if len(s.cand) == 0 {
			return a.setStatus("no unlisted private keys found under the home directory", false), true
		}
		s.mode = keyImportPick
		return nil, true

	case keyImportedMsg:
		s.mode = keyBrowse
		return tea.Batch(s.load(),
			a.setStatus("imported "+baseName(m.info.Path)+" ("+shortFP(m.info.Fingerprint)+")", false)), true

	case keysLoadedMsg:
		s.items = m.items
		s.agent, s.agentOK = m.agent, m.agentOK
		s.loaded = true
		if s.cursor >= len(s.items) {
			s.cursor = len(s.items) - 1
		}
		if s.cursor < 0 {
			s.cursor = 0
		}
		return nil, true

	case tea.KeyMsg:
		if s.mode == keyImportPick {
			switch m.String() {
			case "esc":
				s.mode = keyBrowse
				return a.setStatus("cancelled", false), true
			case "up", "k":
				if s.candCursor > 0 {
					s.candCursor--
				}
				return nil, true
			case "down", "j":
				if s.candCursor < len(s.cand)-1 {
					s.candCursor++
				}
				return nil, true
			case "r":
				return findCandidatesCmd(), true
			case "enter":
				if s.candCursor >= 0 && s.candCursor < len(s.cand) {
					return importKeyCmd(s.cand[s.candCursor]), true
				}
				return nil, true
			}
			return nil, false // q, ? and the rest stay global
		}
		if s.mode == keyGenName {
			switch m.String() {
			case "esc":
				s.mode = keyBrowse
				s.input.Blur()
				return a.setStatus("cancelled", false), true
			case "enter":
				name := strings.TrimSpace(s.input.Value())
				s.mode = keyBrowse
				s.input.Blur()
				job := &logJob{
					title:  "key gen",
					origin: screenKeys,
					fn: func(emit func(string)) error {
						return genKeyJob(name, emit)
					},
				}
				return tea.Batch(nav(screenLog, job), s.load()), true
			}
			var cmd tea.Cmd
			s.input, cmd = s.input.Update(m)
			return cmd, true
		}
		switch m.String() {
		case "up", "k":
			if s.cursor > 0 {
				s.cursor--
			}
			return nil, true
		case "down", "j":
			if s.cursor < len(s.items)-1 {
				s.cursor++
			}
			return nil, true
		case "g":
			s.mode = keyGenName
			s.input.SetValue("")
			return textinput.Blink, true
		case "i":
			// Import a key that already exists somewhere under $HOME.
			return findCandidatesCmd(), true
		case "enter":
			if it, ok := s.selected(); ok {
				return tea.Batch(copyPubCmd(it.info.PubPath),
					a.setStatus("public key of "+baseName(it.info.Path)+" copied to clipboard", false)), true
			}
			return nil, true
		case "a":
			if it, ok := s.selected(); ok {
				path := it.info.Path
				job := &logJob{
					title:  "ssh-add " + baseName(path),
					origin: screenKeys,
					fn: func(emit func(string)) error {
						emit("Loading " + path + " into ssh-agent")
						if err := ssh.AgentAdd(path); err != nil {
							return err
						}
						emit("loaded")
						return nil
					},
				}
				return tea.Batch(nav(screenLog, job), s.load()), true
			}
			return nil, true
		case "x":
			if it, ok := s.selected(); ok && it.info.Loaded {
				path := it.info.Path
				job := &logJob{
					title:  "ssh-add -d " + baseName(path),
					origin: screenKeys,
					fn: func(emit func(string)) error {
						emit("Removing " + path + " from ssh-agent")
						return ssh.AgentRemove(path)
					},
				}
				return tea.Batch(nav(screenLog, job), s.load()), true
			}
			return nil, true
		case "d":
			it, ok := s.selected()
			if !ok {
				return nil, true
			}
			if s.confirm == it.info.Path {
				s.confirm = ""
				path := it.info.Path
				job := &logJob{
					title:  "delete key " + baseName(path),
					origin: screenKeys,
					fn: func(emit func(string)) error {
						emit("Removing " + path + " (+ .pub)")
						if err := ssh.KeyRemove(path); err != nil {
							return err
						}
						emit("removed")
						return nil
					},
				}
				return tea.Batch(nav(screenLog, job), s.load()), true
			}
			s.confirm = it.info.Path
			return a.setStatus("press d again to delete "+baseName(it.info.Path), true), true
		case "r":
			return s.load(), true
		}
		return nil, false
	}
	return nil, false
}

func (s *keysScreen) selected() (keyItem, bool) {
	if s.cursor >= 0 && s.cursor < len(s.items) {
		return s.items[s.cursor], true
	}
	return keyItem{}, false
}

func (s *keysScreen) view(a *App) string {
	var b strings.Builder
	if s.mode == keyImportPick {
		b.WriteString(styleDim.Render("private keys under $HOME that are not in the inventory yet:") + "\n\n")
		for i, p := range s.cand {
			cursor := "  "
			if i == s.candCursor {
				cursor = styleSelected.Render("❯ ")
			}
			b.WriteString(cursor + styleValue.Render(p) + "\n")
		}
		b.WriteString("\n" + styleDim.Render("enter=import  r=search again  esc=cancel"))
		return b.String()
	}
	agent := styleDim.Render("agent: checking…")
	if s.agent != "" {
		if s.agentOK {
			agent = styleOK.Render("● agent: ") + styleDim.Render(s.agent)
		} else {
			agent = styleErr.Render("○ agent: ") + styleDim.Render(s.agent)
		}
	}
	b.WriteString(agent + "\n\n")
	if !s.loaded && len(s.items) == 0 {
		b.WriteString(styleDim.Render("loading keys…"))
		return b.String()
	}
	if len(s.items) == 0 {
		b.WriteString(styleDim.Render("no keys in ~/.ssh — press ") + styleKey.Render("g") +
			styleDim.Render(" to generate one or ") + styleKey.Render("i") +
			styleDim.Render(" to import an existing one"))
		return b.String()
	}
	for i, it := range s.items {
		cursor := "  "
		if i == s.cursor {
			cursor = styleSelected.Render("❯ ")
		}
		b.WriteString(cursor + it.Title() + "  " + it.Description() + "\n")
	}
	if s.confirm != "" {
		b.WriteString("\n" + styleErr.Render("press d again to delete "+baseName(s.confirm)))
	}
	if s.mode == keyGenName {
		b.WriteString("\n" + styleDim.Render("new key name:") + " " + s.input.View())
	}
	return b.String()
}

func (s *keysScreen) helpLines() [][2]string {
	if s.mode == keyImportPick {
		return [][2]string{
			{"↑/↓", "select a key"},
			{"enter", "import it into ~/.ssh"},
			{"r", "search again"},
			{"esc", "cancel"},
		}
	}
	return [][2]string{
		{"enter", "copy public key"},
		{"g", "generate key"},
		{"i", "import existing key"},
		{"a", "add to agent"},
		{"x", "remove from agent"},
		{"d", "delete key"},
		{"r", "refresh"},
		{"esc", "back"},
	}
}

// findCandidatesCmd searches the home directory for private keys that
// are not in the inventory yet (runs off the UI thread).
func findCandidatesCmd() tea.Cmd {
	return func() tea.Msg {
		paths, err := ssh.FindExistingKeys()
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		return importCandidatesMsg{paths: paths}
	}
}

// importKeyCmd registers one existing key (copying it into ~/.ssh when
// it lives elsewhere) via the shared emit path of the log screen.
func importKeyCmd(path string) tea.Cmd {
	return func() tea.Msg {
		info, err := ssh.KeyImport(path, "", false)
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		return keyImportedMsg{info: info}
	}
}

// genKeyJob creates a key via the log screen.
func genKeyJob(name string, emit func(string)) error {
	dir, err := ssh.SshDir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "id_ed25519")
	if name != "" {
		path += "_" + name
	}
	emit("Generating ed25519 key: " + path)
	info, err := ssh.KeyGen(path, "ed25519", "", false)
	if err != nil {
		return err
	}
	emit("fingerprint: " + info.Fingerprint)
	emit("comment:     " + info.Comment)
	emit("next: press a to load it into the agent")
	return nil
}

func copyPubCmd(pubPath string) tea.Cmd {
	return func() tea.Msg {
		data, err := readFile(pubPath)
		if err != nil {
			return statusMsg{text: err.Error(), err: true}
		}
		copyOSC52(strings.TrimSpace(data))
		return nil
	}
}
