package ui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jflorberg/lazymake/internal/makefile"
)

// form asks for the arguments of a target: a field for every variable the
// Makefile shows it can be given, and a last one for anything else.
type form struct {
	target string
	fields []field
	at     int
}

type field struct {
	param makefile.Param // without a name for the last field
	value string
}

// openForm starts filling in arguments for the selected target, with what was
// entered last time.
func (m *Model) openForm() {
	t := m.current()
	f := &form{target: t.Name}
	for _, p := range t.Params {
		f.fields = append(f.fields, field{param: p, value: m.values[t.Name][p.Name]})
	}
	f.fields = append(f.fields, field{value: m.values[t.Name][""]})
	m.form, m.mode = f, enteringArgs
}

func (f *form) args() ([]string, error) {
	var args []string
	for _, x := range f.fields {
		switch {
		case x.param.Name == "":
			more, err := splitArgs(x.value)
			if err != nil {
				return nil, err
			}
			args = append(args, more...)
		case x.value != "":
			// It is easy to type the name again out of habit.
			value := strings.TrimPrefix(x.value, x.param.Name+"=")
			// make expands what it is given, so a literal $ is doubled.
			args = append(args, x.param.Name+"="+strings.ReplaceAll(value, "$", "$$"))
		}
	}
	return args, nil
}

func (m *Model) formKey(msg tea.KeyPressMsg) tea.Cmd {
	f := m.form
	x := &f.fields[f.at]
	switch msg.String() {
	case "esc", "ctrl+c":
		m.mode, m.form = browsing, nil
	case "tab", "down":
		f.at = (f.at + 1) % len(f.fields)
	case "shift+tab", "up":
		f.at = (f.at + len(f.fields) - 1) % len(f.fields)
	case "left", "right":
		if n := len(x.param.Choices); n > 0 {
			// Before the first choice is "", which leaves the variable out.
			step := map[string]int{"left": n, "right": 1}[msg.String()]
			i := slices.Index(x.param.Choices, x.value) + 1
			x.value = append([]string{""}, x.param.Choices...)[(i+step)%(n+1)]
		}
	case "enter", "ctrl+t":
		args, err := f.args()
		if err != nil {
			m.message = err.Error()
			return nil
		}
		values := map[string]string{}
		for _, y := range f.fields {
			values[y.param.Name] = y.value
		}
		m.values[f.target] = values
		m.mode, m.form = browsing, nil
		t := m.current()
		return m.launch(f.target, args, msg.String() == "ctrl+t" || t != nil && m.needsTerminal(t))
	default:
		x.value = edit(x.value, msg)
	}
	return nil
}

// missing returns the name of a required variable that args leave out.
func missing(t *makefile.Target, args []string) string {
	for _, p := range t.Params {
		given := slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, p.Name+"=") })
		if p.Required && !given {
			return p.Name
		}
	}
	return ""
}

func (m *Model) formLines(width int) []string {
	f := m.form
	var out []string
	if t := m.current(); t != nil && t.Doc != "" {
		out = append(out, t.Summary(), "")
	}
	name := len("other")
	for _, x := range f.fields {
		name = max(name, len(x.param.Name))
	}
	name = min(name, width/3)
	for i, x := range f.fields {
		label, hint := x.param.Name, x.param.Hint()
		if label == "" {
			label, hint = "other", "such as -j4 or NAME=value"
		}
		marker, value := "  ", x.value
		if i == f.at {
			marker = m.s.accent.Render("▸ ")
			value += m.s.selected.Render(" ")
			if len(x.param.Choices) > 0 {
				hint += "  (←/→)"
			}
		}
		line := marker + m.s.bold.Render(fit(label, name)) + "  " + value
		if hint != "" {
			line += "  " + m.s.dim.Render(hint)
		}
		out = append(out, line)
	}
	preview := "make " + f.target
	if args, err := f.args(); err == nil {
		for _, a := range args {
			preview += " " + quoted(a)
		}
	}
	return append(out, "", m.s.dim.Render("$ "+preview))
}

// quoted writes an argument the way it would be typed in a shell.
func quoted(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"'$\\`|&;<>()*?[]{}!#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
