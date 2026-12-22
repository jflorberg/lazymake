// Package ui is the terminal interface.
package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/jflorberg/lazymake/internal/makefile"
	"github.com/jflorberg/lazymake/internal/runner"
	"github.com/jflorberg/lazymake/internal/vt"
)

type mode int

const (
	browsing mode = iota
	filtering
	enteringArgs
	confirmingRun
	confirmingQuit
	quitting
	helping
)

// Model is the Bubble Tea model for the whole program.
type Model struct {
	file   *makefile.File
	runner *runner.Runner
	stamps map[string]time.Time // modification times of the files read

	width, height int
	mode          mode
	input         string // text being typed: a filter or arguments
	filter        string
	showAll       bool // also list targets that look like files
	selected      string
	listTop       int

	outputFocus bool
	zoom        bool
	showInfo    bool // show the recipe even though there is output
	infoTop     int
	scrolls     map[string]scroll
	args        map[string]string // last arguments typed per target

	pending func() tea.Cmd // what to do once a dangerous run is confirmed

	message string
}

// scroll is where the output of a target is being read. The zero value
// follows the end.
type scroll struct {
	held bool
	at   vt.Anchor
}

type (
	changedMsg struct{}
	tickMsg    struct{}
	stoppedMsg struct{}
	restartMsg struct{ target string }
	ranMsg     struct {
		target string
		err    error
	}
)

// New returns the model for a parsed Makefile.
func New(file *makefile.File, r *runner.Runner) *Model {
	m := &Model{
		file: file, runner: r, stamps: stamps(file.Sources),
		scrolls: map[string]scroll{}, args: map[string]string{},
	}
	m.keepSelection()
	return m
}

func (m *Model) Init() tea.Cmd { return tea.Batch(m.waitForChange(), tick()) }

// waitForChange reports output from the runs. The pause gathers bursts, so a
// chatty target doesn't redraw the screen for every line.
func (m *Model) waitForChange() tea.Cmd {
	return func() tea.Msg {
		<-m.runner.Changed()
		time.Sleep(30 * time.Millisecond)
		return changedMsg{}
	}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
	case changedMsg:
		return m, m.waitForChange()
	case tickMsg:
		m.reload()
		return m, tick()
	case stoppedMsg:
		return m, tea.Quit
	case restartMsg:
		m.start(msg.target)
	case ranMsg:
		m.message = msg.target + " finished"
		if msg.err != nil {
			m.message = fmt.Sprintf("%s: %v", msg.target, msg.err)
		}
	case tea.PasteMsg:
		if m.mode == filtering || m.mode == enteringArgs {
			m.typed(msg.Content)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	m.message = ""
	switch m.mode {
	case filtering, enteringArgs:
		return m.inputKey(msg)
	case confirmingRun:
		// Only y: enter is too easily pressed twice.
		do := m.pending
		m.mode, m.pending = browsing, nil
		if msg.String() != "y" {
			m.message = "not run"
			return nil
		}
		return do()
	case confirmingQuit:
		if k := msg.String(); k == "y" || k == "enter" || k == "ctrl+c" || k == "q" {
			m.mode = quitting
			return func() tea.Msg {
				m.runner.StopAll()
				return stoppedMsg{}
			}
		}
		m.mode = browsing
		return nil
	case quitting:
		if k := msg.String(); k == "ctrl+c" || k == "x" || k == "q" {
			for _, run := range m.runner.Active() {
				run.Stop() // a second stop kills
			}
		}
		return nil
	case helping:
		m.mode = browsing
		return nil
	}

	switch msg.String() {
	case "q", "ctrl+c":
		if len(m.runner.Active()) == 0 {
			return tea.Quit
		}
		m.mode = confirmingQuit
	case "?":
		m.mode = helping
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "g", "home":
		m.move(-1 << 30)
	case "G", "end":
		m.move(1 << 30)
	case "pgup", "ctrl+u":
		m.scrollBy(-m.outputHeight() / 2)
	case "pgdown", "ctrl+d":
		m.scrollBy(m.outputHeight() / 2)
	case "tab":
		m.setFocus(!m.outputFocus)
	case "right", "l":
		m.setFocus(true)
	case "left", "h":
		m.setFocus(false)
	case "z":
		m.zoom = !m.zoom
		m.resize()
	case "v":
		m.showInfo, m.infoTop = !m.showInfo, 0
	case ".":
		m.showAll = !m.showAll
		m.keepSelection()
		m.resize()
	case "/":
		m.mode, m.input = filtering, m.filter
	case "esc":
		switch {
		case m.zoom:
			m.zoom = false
			m.resize()
		case m.outputFocus:
			m.setFocus(false)
		default:
			m.filter = ""
			m.keepSelection()
		}
	case "enter", "a", "r", "t", "x":
		return m.act(msg.String())
	}
	return nil
}

// act handles the keys that do something to the selected target.
func (m *Model) act(key string) tea.Cmd {
	if m.selected == "" {
		return nil
	}
	target := m.selected
	run := m.runner.Get(target)
	active := run != nil && run.Active()
	switch key {
	case "enter":
		if active {
			m.showInfo = false
			m.setFocus(true)
			return nil
		}
		return m.confirm(func() tea.Cmd {
			m.args[target] = ""
			m.start(target)
			return nil
		})
	case "a":
		if active {
			m.message = target + " is running; stop it with x first"
			return nil
		}
		m.mode, m.input = enteringArgs, m.args[target]
	case "r":
		return m.confirm(func() tea.Cmd {
			if run == nil {
				m.start(target)
				return nil
			}
			if s, _ := run.Status(); s == runner.Running {
				run.Stop()
			}
			return func() tea.Msg {
				<-run.Done()
				return restartMsg{target}
			}
		})
	case "x":
		if !active {
			m.message = target + " is not running"
			return nil
		}
		run.Stop()
	case "t":
		if active {
			m.message = target + " is running; stop it with x first"
			return nil
		}
		args, err := splitArgs(m.args[target])
		if err != nil {
			m.message = err.Error()
			return nil
		}
		return m.confirm(func() tea.Cmd {
			return tea.Exec(&foreground{cmd: m.runner.Command(target, args)}, func(err error) tea.Msg {
				return ranMsg{target, err}
			})
		})
	}
	return nil
}

// confirm does it at once, or asks first when the selected target is dangerous.
func (m *Model) confirm(do func() tea.Cmd) tea.Cmd {
	if t := m.current(); t == nil || len(t.Dangers) == 0 {
		return do()
	}
	m.mode, m.pending, m.infoTop = confirmingRun, do, 0
	return nil
}

func (m *Model) start(target string) {
	args, err := splitArgs(m.args[target])
	if err == nil {
		_, err = m.runner.Start(target, args)
	}
	if err != nil {
		m.message = fmt.Sprintf("%s: %v", target, err)
		return
	}
	delete(m.scrolls, target)
	m.showInfo = false
}

func (m *Model) inputKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		if m.mode == enteringArgs {
			target := m.selected
			m.args[target] = m.input
			m.mode = browsing
			return m.confirm(func() tea.Cmd {
				m.start(target)
				return nil
			})
		}
		m.mode = browsing
	case "esc", "ctrl+c":
		if m.mode == filtering {
			m.input = ""
			m.typed("")
		}
		m.mode = browsing
	case "backspace":
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
		m.typed("")
	case "ctrl+w":
		kept := strings.TrimRight(m.input, " ")
		m.input = kept[:strings.LastIndex(kept, " ")+1]
		m.typed("")
	case "ctrl+u":
		m.input = ""
		m.typed("")
	case "up", "down":
		if m.mode == filtering {
			m.step(map[string]int{"up": -1, "down": 1}[msg.String()])
		}
	default:
		m.typed(msg.Text)
	}
	return nil
}

func (m *Model) typed(text string) {
	m.input += strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	if m.mode == filtering {
		m.filter = m.input
		m.keepSelection()
	}
}

// visible returns the targets in the list, after filtering.
func (m *Model) visible() []*makefile.Target {
	words := strings.Fields(strings.ToLower(m.filter))
	var out []*makefile.Target
next:
	for _, t := range m.file.Targets {
		if t.Hidden() && !m.showAll {
			continue
		}
		text := strings.ToLower(t.Name + " " + t.Section + " " + t.Doc)
		for _, w := range words {
			if !strings.Contains(text, w) {
				continue next
			}
		}
		out = append(out, t)
	}
	return out
}

func (m *Model) current() *makefile.Target {
	for _, t := range m.file.Targets {
		if t.Name == m.selected {
			return t
		}
	}
	return nil
}

// keepSelection makes sure the selected target is one that is listed.
func (m *Model) keepSelection() {
	list := m.visible()
	for _, t := range list {
		if t.Name == m.selected {
			return
		}
	}
	m.selected, m.infoTop = "", 0
	if len(list) > 0 {
		m.selected = list[0].Name
	}
}

func (m *Model) move(n int) {
	if m.outputFocus || m.zoom {
		m.scrollBy(n)
	} else {
		m.step(n)
	}
}

func (m *Model) step(n int) {
	list := m.visible()
	for i, t := range list {
		if t.Name == m.selected {
			m.selected = list[min(max(i+n, 0), len(list)-1)].Name
			m.infoTop = 0
			return
		}
	}
}

func (m *Model) setFocus(output bool) {
	m.outputFocus = output
	m.resize() // narrow screens show one pane at a time
}

// shownRun returns the run whose output is on screen, or nil when the right
// pane shows something else.
func (m *Model) shownRun() *runner.Run {
	if m.showInfo || m.mode == confirmingRun || m.selected == "" {
		return nil
	}
	return m.runner.Get(m.selected)
}

func (m *Model) scrollBy(n int) {
	run := m.shownRun()
	if run == nil {
		m.infoTop = max(min(m.infoTop+n, len(m.info(m.outputWidth()))-m.outputHeight()), 0)
		return
	}
	width := m.outputWidth()
	last := max(run.Log.Rows(width)-m.outputHeight(), 0)
	top := last
	if s := m.scrolls[m.selected]; s.held {
		top = min(run.Log.RowOf(width, s.at), last)
	}
	if top = max(top+n, 0); top >= last {
		delete(m.scrolls, m.selected) // back at the end: follow again
		return
	}
	m.scrolls[m.selected] = scroll{held: true, at: run.Log.AnchorAt(width, top)}
}

func (m *Model) resize() {
	if m.width > 0 {
		m.runner.Resize(m.outputWidth(), m.outputHeight())
	}
}

// reload reads the Makefile again if it, or a file it includes, has changed.
func (m *Model) reload() {
	now := stamps(m.file.Sources)
	same := len(now) == len(m.stamps)
	for path, t := range now {
		same = same && t.Equal(m.stamps[path])
	}
	if same {
		return
	}
	file, err := makefile.Parse(m.runner.Dir, m.file.Path)
	if err != nil {
		m.message = err.Error() // tried again on the next tick
		return
	}
	m.file, m.stamps = file, stamps(file.Sources)
	m.message = filepath.Base(file.Path) + " changed, reloaded"
	if m.mode == confirmingRun { // the question was about the old recipe
		m.mode, m.pending = browsing, nil
	}
	m.keepSelection()
	m.resize()
}

func stamps(paths []string) map[string]time.Time {
	out := map[string]time.Time{}
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil {
			out[p] = info.ModTime()
		}
	}
	return out
}

// splitArgs splits arguments the way a shell does, with quotes and
// backslashes but without expanding anything.
func splitArgs(s string) ([]string, error) {
	var (
		args  []string
		word  strings.Builder
		began bool
		quote rune
		esc   bool
	)
	for _, r := range s {
		switch {
		case esc:
			word.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'':
			esc, began = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, began = r, true
		case unicode.IsSpace(r):
			if began {
				args = append(args, word.String())
				word.Reset()
				began = false
			}
		default:
			word.WriteRune(r)
			began = true
		}
	}
	if quote != 0 || esc {
		return nil, errors.New("unfinished quote in the arguments")
	}
	if began {
		args = append(args, word.String())
	}
	return args, nil
}
