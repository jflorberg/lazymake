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

// The sixteen basic colours follow the user's terminal theme.
var (
	accent  = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	bold    = lipgloss.NewStyle().Bold(true)
	dim     = lipgloss.NewStyle().Faint(true)
	green   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	yellow  = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	red     = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	reverse = lipgloss.NewStyle().Reverse(true)
)

const (
	footerHeight = 2
	narrow       = 70 // below this width only one pane fits
	minWidth     = 24
	minHeight    = 8
)

func (m *Model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	v.WindowTitle = "lazymake: " + filepath.Base(m.runner.Dir)
	return v
}

func (m *Model) single() bool { return m.zoom || m.width < narrow }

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
	return max(m.height-footerHeight-2, 1)
}

func (m *Model) screen() string {
	if m.width == 0 {
		return ""
	}
	if m.width < minWidth || m.height < minHeight {
		return "The window is too small."
	}

	height := m.height - footerHeight
	title, status, lines := m.output()
	var body []string
	switch {
	case m.zoom:
		// No borders, so that text can be selected and copied.
		body = append(body, fit(" "+bold.Render(title)+"  "+status, m.width))
		for i := range height - 1 {
			body = append(body, fit(at(lines, i), m.width))
		}
	case m.single() && (m.outputFocus || m.mode == helping || m.mode == confirmingRun):
		body = box(title, status, lines, m.width, height, true)
	case m.single():
		body = m.listBox(height)
	default:
		w := m.listWidth()
		right := box(title, status, lines, m.width-w, height, m.outputFocus)
		for i, l := range m.listBox(height) {
			body = append(body, l+right[i])
		}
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
			lines = append(lines, accent.Render(section))
		}
		icon, elapsed := " ", ""
		if len(t.Dangers) > 0 {
			icon = red.Render("!")
		}
		if run := m.runner.Get(t.Name); run != nil {
			icon, elapsed = symbol(run), duration(run)
		}
		name := fit(t.Name, max(inner-3-len(elapsed), 1))
		if t.Name == m.selected {
			at = len(lines)
			if m.outputFocus {
				name = bold.Render(name)
			} else {
				name = reverse.Render(name)
			}
		}
		lines = append(lines, icon+" "+name+" "+dim.Render(elapsed))
	}
	if len(lines) == 0 {
		lines = []string{dim.Render("no match")}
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
	return box("Targets", status, lines[m.listTop:], width, height, !m.outputFocus)
}

// output returns what the right pane shows.
func (m *Model) output() (title, status string, lines []string) {
	width, height := m.outputWidth(), m.outputHeight()
	if m.mode == helping {
		return "Keys", "", helpLines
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
		status = yellow.Render("running")
	case runner.Stopping:
		status = yellow.Render("stopping")
	case runner.OK:
		status = green.Render("done")
	case runner.Stopped:
		status = dim.Render("stopped")
	case runner.Failed:
		status = red.Render(fmt.Sprintf("failed (exit %d)", code))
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
		lines = []string{dim.Render("no output")}
	}
	return title, status, lines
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
		add(red, "Careful")
		for _, d := range t.Dangers {
			add(plain, d.Target+" "+d.Why)
			if d.Command != "" {
				add(dim, "  "+d.Command)
			}
		}
		out = append(out, "")
	}
	if len(t.Deps) > 0 {
		add(accent, "Runs first")
		add(plain, strings.Join(t.Deps, " "))
		out = append(out, "")
	}
	if len(t.Recipe) > 0 {
		add(accent, "Recipe")
		for _, l := range t.Recipe {
			add(plain, l)
		}
		out = append(out, "")
	}
	where := fmt.Sprintf("%s:%d", filepath.Base(t.File), t.Line)
	if t.Name == m.file.Default {
		where += "  (default target)"
	}
	add(dim, where)
	return out
}

func (m *Model) footer() []string {
	const hints = "enter run  a args  t terminal  x stop  r rerun  / filter  tab switch  v recipe  z zoom  ? help  q quit"
	first, second := "", hints
	switch m.mode {
	case filtering:
		first = accent.Render("Filter: ") + m.input + reverse.Render(" ")
		second = "enter keep  esc clear"
	case enteringArgs:
		first = accent.Render("make "+m.selected+" ") + m.input + reverse.Render(" ")
		second = "enter run  esc cancel    for example NAME=value or -j4"
	case confirmingRun:
		if t := m.current(); t != nil && len(t.Dangers) > 0 {
			d := t.Dangers[0]
			first = red.Render(fmt.Sprintf("Run %s? %s %s.", t.Name, d.Target, d.Why))
			if d.Target == t.Name {
				first = red.Render(fmt.Sprintf("Run %s? It %s.", t.Name, d.Why))
			}
		}
		second = "y yes  any other key no"
	case confirmingQuit:
		n := len(m.runner.Active())
		first = yellow.Render(fmt.Sprintf("Stop %d running and quit?", n))
		second = "y yes  any other key no"
	case quitting:
		first = yellow.Render(fmt.Sprintf("Stopping %d...", len(m.runner.Active())))
		second = "x kill now"
	case helping:
		second = "any key closes"
	default:
		first = m.note()
	}
	return []string{fit(" "+first, m.width), fit(" "+dim.Render(second), m.width)}
}

// note is the line above the key hints: a message, or the selected target's
// description.
func (m *Model) note() string {
	if m.message != "" {
		return yellow.Render(m.message)
	}
	if run := m.shownRun(); run != nil {
		if s, _ := run.Status(); s == runner.Failed {
			tail := strings.ToLower(run.Log.Tail(20))
			if strings.Contains(tail, "not a tty") || strings.Contains(tail, "not a terminal") {
				return yellow.Render("This target needs a terminal: press t")
			}
		}
	}
	if t := m.current(); t != nil {
		return t.Summary()
	}
	return ""
}

func symbol(run *runner.Run) string {
	switch s, _ := run.Status(); s {
	case runner.Running:
		return yellow.Render("●")
	case runner.Stopping:
		return yellow.Render("◌")
	case runner.OK:
		return green.Render("✓")
	case runner.Failed:
		return red.Render("✗")
	default:
		return dim.Render("■")
	}
}

func duration(run *runner.Run) string {
	d := run.Elapsed()
	switch {
	case d < 10*time.Second && !run.Active():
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

func box(title, status string, lines []string, width, height int, focused bool) []string {
	border := dim
	if focused {
		border = accent
	}
	if status != "" {
		status = " " + ansi.Truncate(status, max(width/2, 1), "…") + " "
	}
	title = " " + ansi.Truncate(title, max(width-ansi.StringWidth(status)-6, 1), "…") + " "
	gap := max(width-4-ansi.StringWidth(title)-ansi.StringWidth(status), 0)
	out := []string{border.Render("╭─") + bold.Render(title) +
		border.Render(strings.Repeat("─", gap)) + status + border.Render("─╮")}
	side := border.Render("│")
	for i := range height - 2 {
		out = append(out, side+" "+fit(at(lines, i), width-4)+" "+side)
	}
	return append(out, border.Render("╰"+strings.Repeat("─", width-2)+"╯"))
}

var helpLines = strings.Split(strings.TrimSpace(`
enter      run, or go to the output if it is running
a          run with arguments, such as NAME=value
t          run in the real terminal, for targets that ask for input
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
.          also list targets that look like files
q          quit; asks first if something is running`), "\n")
