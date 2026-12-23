package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jflorberg/lazymake/internal/runner"
)

const (
	footerHeight = 2
	narrow       = 70 // below this width only one pane fits
	minWidth     = 24
	minHeight    = 8
	headerFrom   = 20 // the header needs at least this many rows
)

func (m *Model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	v.BackgroundColor, v.ForegroundColor = m.s.background, m.s.text
	v.WindowTitle = "lazymake: " + filepath.Base(m.runner.Dir)
	return v
}

func (m *Model) single() bool { return m.zoom || m.width < narrow }

// headerHeight is 0 when the window has better use for the rows.
func (m *Model) headerHeight() int {
	if m.zoom || m.height < headerFrom || m.width < logoWidth+2 {
		return 0
	}
	return logoRows
}

// header is the logo, with facts about the project next to it.
func (m *Model) header() []string {
	facts := []string{
		m.s.bold.Render(filepath.Base(m.runner.Dir)),
		m.s.dim.Render(fmt.Sprintf("%s, %d targets", filepath.Base(m.file.Path), len(m.file.Targets))),
		m.s.dim.Render("nothing running"),
	}
	if n := len(m.runner.Active()); n > 0 {
		facts[2] = m.s.busy.Render(fmt.Sprintf("● %d running", n))
	}
	var out []string
	for i, l := range m.s.logo {
		out = append(out, fit(" "+l+"  "+facts[i], m.width))
	}
	return out
}

// sidePane reports whether the right pane is the one to show when only one
// fits.
func (m *Model) sidePane() bool {
	switch m.mode {
	case helping, confirmingRun, enteringArgs, choosingTheme:
		return true
	}
	return m.outputFocus
}

// listWidth is the outer width of the target list.
func (m *Model) listWidth() int {
	if m.single() {
		return m.width
	}
	longest := 0
	for _, t := range m.file.Targets {
		if !t.Hidden() || m.showAll {
			longest = max(longest, ansi.StringWidth(t.Name))
		}
	}
	// Borders, padding, icon and elapsed time come on top of the name.
	return min(max(longest+13, 28), m.width*2/5)
}

// outputWidth and outputHeight are the size of the text area on the right.
func (m *Model) outputWidth() int {
	switch {
	case m.zoom:
		return max(m.width, 1)
	case m.single():
		return max(m.width-4, 1)
	}
	return max(m.width-m.listWidth()-4, 1)
}

func (m *Model) outputHeight() int {
	if m.zoom {
		return max(m.height-footerHeight-1, 1)
	}
	return max(m.height-m.headerHeight()-footerHeight-2, 1)
}

func (m *Model) screen() string {
	if m.width == 0 {
		return ""
	}
	if m.width < minWidth || m.height < minHeight {
		return "The window is too small."
	}

	height := m.height - m.headerHeight() - footerHeight
	title, status, lines := m.output()
	var body []string
	switch {
	case m.zoom:
		// No borders, so that text can be selected and copied.
		body = append(body, fit(" "+m.s.bold.Render(title)+"  "+status, m.width))
		for i := range height - 1 {
			body = append(body, fit(at(lines, i), m.width))
		}
	case m.single() && m.sidePane():
		body = m.box(title, status, lines, m.width, height, true)
	case m.single():
		body = m.listBox(height)
	default:
		w := m.listWidth()
		right := m.box(title, status, lines, m.width-w, height, m.outputFocus)
		for i, l := range m.listBox(height) {
			body = append(body, l+right[i])
		}
	}
	if m.headerHeight() > 0 {
		body = append(m.header(), body...)
	}
	return strings.Join(append(body, m.footer()...), "\n")
}

func (m *Model) listBox(height int) []string {
	width := m.listWidth()
	inner := width - 4
	var lines []string
	at, section := 0, ""
	for _, t := range m.visible() {
		if t.Section != section {
			section = t.Section
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, m.s.accent.Render(section))
		}
		icon, elapsed := " ", ""
		if len(t.Dangers) > 0 {
			icon = m.s.bad.Render("!")
		}
		if run := m.runner.Get(t.Name); run != nil {
			icon, elapsed = m.symbol(run), duration(run)
		}
		if f, ok := m.fronts[t.Name]; ok {
			icon, elapsed = m.s.good.Render("✓"), short(f.took, true)
			if f.err != nil {
				icon = m.s.bad.Render("✗")
			}
		}
		name := fit(t.Name, max(inner-3-len(elapsed), 1))
		if t.Name == m.selected {
			at = len(lines)
			if m.outputFocus {
				name = m.s.bold.Render(name)
			} else {
				name = m.s.selected.Render(name)
			}
		}
		lines = append(lines, icon+" "+name+" "+m.s.dim.Render(elapsed))
	}
	if len(lines) == 0 {
		lines = []string{m.s.dim.Render("no match")}
	}

	// Keep the selection in view, along with the heading above it.
	rows := height - 2
	if at < m.listTop+2 {
		m.listTop = at - 2
	}
	if at >= m.listTop+rows {
		m.listTop = at - rows + 1
	}
	m.listTop = max(min(m.listTop, len(lines)-rows), 0)

	status := ""
	if m.filter != "" {
		status = "/" + m.filter
	}
	return m.box("Targets", status, lines[m.listTop:], width, height, !m.outputFocus)
}

// output returns what the right pane shows.
func (m *Model) output() (title, status string, lines []string) {
	width, height := m.outputWidth(), m.outputHeight()
	switch m.mode {
	case helping:
		return "Keys", "", helpLines
	case enteringArgs:
		return "make " + m.form.target, "", m.formLines(width)
	case choosingTheme:
		return "Theme", "", m.themeLines()
	}
	run := m.shownRun()
	if run == nil {
		all := m.info(width)
		return m.selected, "", all[min(m.infoTop, len(all)):]
	}

	title = strings.Join(append([]string{run.Target}, run.Args...), " ")
	state, code := run.Status()
	switch state {
	case runner.Running:
		status = m.s.busy.Render("running")
	case runner.Stopping:
		status = m.s.busy.Render("stopping")
	case runner.OK:
		status = m.s.good.Render("done")
	case runner.Stopped:
		status = m.s.dim.Render("stopped")
	case runner.Failed:
		status = m.s.bad.Render(fmt.Sprintf("failed (exit %d)", code))
	}
	status += " " + duration(run)

	total := run.Log.Rows(width)
	top := max(total-height, 0)
	if s := m.scrolls[m.selected]; s.held {
		top = min(run.Log.RowOf(width, s.at), top)
		status = fmt.Sprintf("%d more below  ", max(total-top-height, 0)) + status
	}
	lines = run.Log.Render(width, top, height)
	if total == 0 && !run.Active() {
		lines = []string{m.s.dim.Render("no output")}
	}
	return title, status, lines
}

func (m *Model) themeLines() []string {
	var out []string
	for i, t := range themes {
		name := " " + fit(t.name, 14)
		if i == m.theme {
			name = m.s.selected.Render(name)
		}
		s := newStyles(t)
		swatch := s.accent.Render("██") + s.good.Render("██") + s.busy.Render("██") + s.bad.Render("██")
		out = append(out, name+"  "+swatch)
	}
	return append(out, "", m.s.dim.Render("Colours that programs print follow your terminal."))
}

// info describes the selected target: what it is for and what it runs.
func (m *Model) info(width int) []string {
	t := m.current()
	if t == nil {
		return []string{""}
	}
	var out []string
	add := func(style lipgloss.Style, text string) {
		text = strings.ReplaceAll(ansi.Strip(text), "\t", "    ")
		for l := range strings.SplitSeq(ansi.Wrap(text, width, ""), "\n") {
			out = append(out, style.Render(l))
		}
	}
	plain := lipgloss.NewStyle()
	if t.Doc != "" {
		add(plain, t.Doc)
		out = append(out, "")
	}
	if len(t.Dangers) > 0 {
		add(m.s.bad, "Careful")
		for _, d := range t.Dangers {
			add(plain, d.Target+" "+d.Why)
			if d.Command != "" {
				add(m.s.dim, "  "+d.Command)
			}
		}
		out = append(out, "")
	}
	if m.needsTerminal(t) {
		why := "It asks for input (" + t.Input + ")."
		if t.Input == "" {
			why = "You chose this earlier."
		}
		add(m.s.accent, "Runs in the terminal")
		add(plain, why+" With b it runs in the background, where questions get an empty answer.")
		out = append(out, "")
	}
	if len(t.Params) > 0 {
		add(m.s.accent, "Arguments (press a to fill in)")
		for _, p := range t.Params {
			add(plain, strings.TrimSpace(p.Name+"  "+p.Hint()))
		}
		out = append(out, "")
	}
	if len(t.Deps) > 0 {
		add(m.s.accent, "Runs first")
		add(plain, strings.Join(t.Deps, " "))
		out = append(out, "")
	}
	if len(t.Recipe) > 0 {
		add(m.s.accent, "Recipe")
		for _, l := range t.Recipe {
			add(plain, l)
		}
		out = append(out, "")
	}
	where := fmt.Sprintf("%s:%d", filepath.Base(t.File), t.Line)
	if t.Name == m.file.Default {
		where += "  (default target)"
	}
	add(m.s.dim, where)
	return out
}

func (m *Model) footer() []string {
	const hints = "enter run  a args  t terminal  x stop  r rerun  / filter  tab switch  c theme  ? help  q quit"
	first, second := "", hints
	switch m.mode {
	case filtering:
		first = m.s.accent.Render("Filter: ") + m.filter + m.s.selected.Render(" ")
		second = "enter keep  esc clear"
	case enteringArgs:
		first = m.s.busy.Render(m.message)
		second = "enter run  tab next field  ctrl+t run in the terminal  esc cancel"
	case choosingTheme:
		first = "Theme: " + themes[m.theme].name
		second = "up/down preview  enter save  esc cancel"
	case confirmingRun:
		if t := m.current(); t != nil && len(t.Dangers) > 0 {
			d := t.Dangers[0]
			first = m.s.bad.Render(fmt.Sprintf("Run %s? %s %s.", t.Name, d.Target, d.Why))
			if d.Target == t.Name {
				first = m.s.bad.Render(fmt.Sprintf("Run %s? It %s.", t.Name, d.Why))
			}
		}
		second = "y yes  any other key no"
	case confirmingQuit:
		n := len(m.runner.Active())
		first = m.s.busy.Render(fmt.Sprintf("Stop %d running and quit?", n))
		second = "y yes  any other key no"
	case quitting:
		first = m.s.busy.Render(fmt.Sprintf("Stopping %d...", len(m.runner.Active())))
		second = "x kill now"
	case helping:
		second = "any key closes"
	default:
		first = m.note()
	}
	return []string{fit(" "+first, m.width), fit(" "+m.s.dim.Render(second), m.width)}
}

// note is the line above the key hints: a message, or the selected target's
// description.
func (m *Model) note() string {
	if m.message != "" {
		return m.s.busy.Render(m.message)
	}
	if m.asksForTerminal() {
		return m.s.busy.Render(m.selected + " needs a terminal. Run it there, now and from now on? y/n")
	}
	if t := m.current(); t != nil {
		return t.Summary()
	}
	return ""
}

func (m *Model) symbol(run *runner.Run) string {
	switch s, _ := run.Status(); s {
	case runner.Running:
		return m.s.busy.Render("●")
	case runner.Stopping:
		return m.s.busy.Render("◌")
	case runner.OK:
		return m.s.good.Render("✓")
	case runner.Failed:
		return m.s.bad.Render("✗")
	default:
		return m.s.dim.Render("■")
	}
}

func duration(run *runner.Run) string {
	return short(run.Elapsed(), !run.Active())
}

func short(d time.Duration, over bool) string {
	switch {
	case d < 10*time.Second && over:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02d", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh%02d", int(d.Hours()), int(d.Minutes())%60)
	}
}

// fit makes s exactly width cells wide.
func fit(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(width-ansi.StringWidth(s), 0))
}

func at(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return ""
}

func (m *Model) box(title, status string, lines []string, width, height int, focused bool) []string {
	border := m.s.dim
	if focused {
		border = m.s.accent
	}
	if status != "" {
		status = " " + ansi.Truncate(status, max(width/2, 1), "…") + " "
	}
	title = " " + ansi.Truncate(title, max(width-ansi.StringWidth(status)-6, 1), "…") + " "
	gap := max(width-4-ansi.StringWidth(title)-ansi.StringWidth(status), 0)
	out := []string{border.Render("╭─") + m.s.bold.Render(title) +
		border.Render(strings.Repeat("─", gap)) + status + border.Render("─╮")}
	side := border.Render("│")
	for i := range height - 2 {
		out = append(out, side+" "+fit(at(lines, i), width-4)+" "+side)
	}
	return append(out, border.Render("╰"+strings.Repeat("─", width-2)+"╯"))
}

var helpLines = strings.Split(strings.TrimSpace(`
enter      run, or go to the output if it is running
a          fill in arguments and run
t          run in the real terminal; enter does so by itself for targets
           that ask for input
b          run in the background even so
x          stop; press again to kill
r          run again with the same arguments
!          marks targets that can't be undone; they ask first

up/down    move, or scroll when the output has focus
tab        switch between the list and the output
pgup/pgdn  scroll the output (also ctrl+u and ctrl+d)
g/G        first/last; at the end the output is followed
z          zoom the output, without borders for easy copying
v          show the recipe instead of the output

/          filter by name, section or description
c          choose a colour theme
.          also list targets that look like files
q          quit; asks first if something is running`), "\n")
