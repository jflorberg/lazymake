// Package ui is the terminal interface.
package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/jflorberg/lazymake/internal/config"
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
	choosingTheme
)

// Model is the Bubble Tea model for the whole program.
type Model struct {
	file   *makefile.File
	runner *runner.Runner
	stamps map[string]time.Time // modification times of the files read

	width, height int
	mode          mode
	filter        string
	showAll       bool // also list targets that look like files
	selected      string
	listTop       int

	outputFocus bool
	zoom        bool
	showInfo    bool // show the recipe even though there is output
	infoTop     int
	scrolls     map[string]scroll
	last        map[string][]string          // arguments of the latest run, per target
	values      map[string]map[string]string // what was last filled in, per target
	form        *form

	pending func() tea.Cmd // what to do once a dangerous run is confirmed

	s        styles
	theme    int // position in themes
	oldTheme int // what to go back to when choosing is cancelled
	conf     config.Config
	save     func(change func(*config.Config)) error

	fronts   map[string]front       // latest run in the terminal, when nothing ran after it
	declined map[string]*runner.Run // failed runs whose question was answered with no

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
		front  front
	}
)

// front is the result of a run in the terminal.
type front struct {
	err  error
	took time.Duration
}

// New returns the model for a parsed Makefile. An unknown theme in the
// settings gives the first one. save is called with changes to keep.
func New(file *makefile.File, r *runner.Runner, conf config.Config, save func(change func(*config.Config)) error) *Model {
	m := &Model{
		file: file, runner: r, stamps: stamps(file.Sources),
		scrolls: map[string]scroll{}, last: map[string][]string{},
		values: map[string]map[string]string{}, conf: conf, save: save,
		fronts: map[string]front{}, declined: map[string]*runner.Run{},
	}
	m.theme, _ = findTheme(conf.Theme)
	m.s = newStyles(themes[m.theme])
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
		m.fronts[msg.target] = msg.front
		m.message = msg.target + " finished"
		if msg.front.err != nil {
			m.message = fmt.Sprintf("%s: %v", msg.target, msg.front.err)
		}
	case tea.PasteMsg:
		switch m.mode {
		case filtering:
			m.setFilter(m.filter + printable(msg.Content))
		case enteringArgs:
			m.form.fields[m.form.at].value += printable(msg.Content)
		}
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	m.message = ""
	switch m.mode {
	case filtering:
		m.filterKey(msg)
		return nil
	case enteringArgs:
		return m.formKey(msg)
	case choosingTheme:
		m.themeKey(msg)
		return nil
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
		m.mode = filtering
	case "c":
		m.mode, m.oldTheme = choosingTheme, m.theme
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
	case "enter", "a", "b", "r", "t", "x":
		return m.act(msg.String())
	case "y", "n":
		if m.asksForTerminal() {
			return m.answer(msg.String() == "y")
		}
	}
	return nil
}

// act handles the keys that do something to the selected target.
func (m *Model) act(key string) tea.Cmd {
	t := m.current()
	if t == nil {
		return nil
	}
	target := t.Name
	run := m.runner.Get(target)
	active := run != nil && run.Active()
	switch key {
	case "enter":
		if active {
			m.showInfo = false
			m.setFocus(true)
			return nil
		}
		if name := missing(t, nil); name != "" {
			m.openForm()
			m.message = name + " is needed"
			return nil
		}
		return m.launch(target, nil, m.needsTerminal(t))
	case "a", "b", "t":
		if active {
			m.message = target + " is running; stop it with x first"
			return nil
		}
		if key == "a" {
			m.openForm()
			return nil
		}
		if name := missing(t, m.last[target]); name != "" {
			m.openForm()
			m.message = name + " is needed"
			return nil
		}
		if key == "b" {
			if m.remembered(target) { // the way to undo a yes
				if err := m.remember(target, false); err != nil {
					m.message = "not saved: " + err.Error()
				}
			}
			return m.launch(target, m.last[target], false)
		}
		return m.launch(target, m.last[target], true)
	case "r":
		if !active {
			return m.launch(target, m.last[target], m.needsTerminal(t))
		}
		return m.confirm(func() tea.Cmd {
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
	}
	return nil
}

// launch runs the selected target, in the background or in the real terminal.
func (m *Model) launch(target string, args []string, terminal bool) tea.Cmd {
	return m.confirm(func() tea.Cmd {
		m.last[target] = args
		if !terminal {
			m.start(target)
			return nil
		}
		f := &foreground{cmd: m.runner.Command(target, args)}
		return tea.Exec(f, func(err error) tea.Msg {
			return ranMsg{target, front{err, f.took}}
		})
	})
}

// needsTerminal reports whether a target should be run in the terminal: it
// asks for input, or the user has said so before.
func (m *Model) needsTerminal(t *makefile.Target) bool {
	return t.Input != "" || m.remembered(t.Name)
}

func (m *Model) remembered(target string) bool {
	return slices.Contains(m.conf.Terminal[m.file.Path], target)
}

func (m *Model) remember(target string, on bool) error {
	return m.keep(func(c *config.Config) { c.SetTerminal(m.file.Path, target, on) })
}

// keep changes the settings, here and on disk.
func (m *Model) keep(change func(*config.Config)) error {
	change(&m.conf)
	return m.save(change)
}

var terminalErrors = []string{
	"not a tty", "not a terminal", "a terminal is required", "requires a terminal", "requires a tty",
	"no tty present", "/dev/tty", "inappropriate ioctl", "eof when reading a line",
}

// asksForTerminal reports whether the run on screen failed because it had no
// terminal, and the user hasn't said what to do about it. It is a question
// rather than an automatic new run: the target may have done something before
// it stopped.
func (m *Model) asksForTerminal() bool {
	run := m.shownRun()
	if m.mode != browsing || run == nil || m.declined[m.selected] == run {
		return false
	}
	if s, _ := run.Status(); s != runner.Failed {
		return false
	}
	tail := strings.ToLower(run.Log.Tail(20))
	return slices.ContainsFunc(terminalErrors, func(e string) bool { return strings.Contains(tail, e) })
}

func (m *Model) answer(yes bool) tea.Cmd {
	target := m.selected
	if !yes {
		m.declined[target] = m.runner.Get(target)
		return nil
	}
	if err := m.remember(target, true); err != nil {
		m.message = "not saved: " + err.Error()
	}
	return m.launch(target, m.last[target], true)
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
	if _, err := m.runner.Start(target, m.last[target]); err != nil {
		m.message = fmt.Sprintf("%s: %v", target, err)
		return
	}
	delete(m.scrolls, target)
	delete(m.fronts, target)
	m.showInfo = false
}

func (m *Model) filterKey(msg tea.KeyPressMsg) {
	switch msg.String() {
	case "enter":
		m.mode = browsing
	case "esc", "ctrl+c":
		m.mode = browsing
		m.setFilter("")
	case "up":
		m.step(-1)
	case "down":
		m.step(1)
	default:
		m.setFilter(edit(m.filter, msg))
	}
}

func (m *Model) setFilter(text string) {
	m.filter = text
	m.keepSelection()
}

// edit returns text after a key that types or erases.
func edit(text string, msg tea.KeyPressMsg) string {
	switch msg.String() {
	case "backspace":
		if r := []rune(text); len(r) > 0 {
			return string(r[:len(r)-1])
		}
		return text
	case "ctrl+w":
		kept := strings.TrimRight(text, " ")
		return kept[:strings.LastIndex(kept, " ")+1]
	case "ctrl+u":
		return ""
	}
	return text + printable(msg.Text)
}

func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func (m *Model) themeKey(msg tea.KeyPressMsg) {
	show := func(i int) {
		m.theme = (i + len(themes)) % len(themes)
		m.s = newStyles(themes[m.theme])
	}
	switch msg.String() {
	case "up", "k", "shift+tab":
		show(m.theme - 1)
	case "down", "j", "tab", "c":
		show(m.theme + 1)
	case "enter":
		m.mode = browsing
		m.message = "theme: " + themes[m.theme].name
		if err := m.keep(func(c *config.Config) { c.Theme = themes[m.theme].name }); err != nil {
			m.message = "the theme was not saved: " + err.Error()
		}
	case "esc", "q", "ctrl+c":
		m.mode = browsing
		show(m.oldTheme)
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
	if m.showInfo || m.mode == confirmingRun || m.mode == enteringArgs || m.selected == "" {
		return nil
	}
	if _, ok := m.fronts[m.selected]; ok { // its output was in the terminal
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
	if m.mode == confirmingRun || m.mode == enteringArgs { // both are about the old file
		m.mode, m.pending, m.form = browsing, nil, nil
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
