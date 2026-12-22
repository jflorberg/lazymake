package makefile

import (
	"os"
	"regexp"
	"slices"
	"strings"
)

// Param is a variable a target can be given on the command line, as in
// "make migrate-new name=add_meals".
type Param struct {
	Name     string
	Default  string   // used when nothing is given; may be empty
	Example  string   // from the description
	Choices  []string // from a description such as "user=anna|erik|sam"
	Required bool     // the recipe stops without it
}

// Hint says in a few words what to fill in.
func (p Param) Hint() string {
	var parts []string
	if p.Required {
		parts = append(parts, "required")
	}
	switch {
	case len(p.Choices) > 0:
		parts = append(parts, strings.Join(p.Choices, " | "))
	case p.Example != "":
		parts = append(parts, "such as "+p.Example)
	}
	switch {
	case strings.Contains(p.Default, "$("):
		parts = append(parts, "worked out by the Makefile")
	case p.Default != "":
		parts = append(parts, "default "+p.Default)
	}
	return strings.Join(parts, ", ")
}

var (
	referenceRE = regexp.MustCompile(`\$[({]([A-Za-z_][\w.-]*)(?::[^(){}]*)?[)}]`)
	shellRefRE  = regexp.MustCompile(`\$\$\{?([A-Za-z_]\w*)`)
	fallbackRE  = regexp.MustCompile(`\$[({]or\s+\$[({]([\w.-]+)[)}]\s*,\s*([^(){}$,]+)[)}]`)
	boundRE     = regexp.MustCompile(`\$[({](?:foreach|eval)\s+([\w.-]+)`)
	examplesRE  = regexp.MustCompile("(?:^|[\\s(`\"'])([A-Za-z_][\\w.-]*)=([^\\s,;()`\"']+)")
	emptyTestRE = regexp.MustCompile(`(?:-[nz]\s+["']?|\$[({]if\s+)\$[({]([\w.-]+)[)}]`)
	givesUpRE   = regexp.MustCompile(`\bexit\s+[1-9]|\bfalse\b|\$[({]error\b`)
)

// builtin are variables make gives a value by itself.
var builtin = map[string]bool{
	"MAKE": true, "MAKEFILE_LIST": true, "MAKEFLAGS": true, "MAKECMDGOALS": true, "MAKELEVEL": true,
	"MAKE_COMMAND": true, "MAKE_VERSION": true, "MAKE_HOST": true, "CURDIR": true, "SHELL": true,
	"AR": true, "AS": true, "CC": true, "CXX": true, "CPP": true, "FC": true, "LD": true, "LEX": true,
	"RM": true, "YACC": true,
}

// findParams works out what t can be given: variables its recipe uses that
// nothing sets or that are set with ?=, and those its description mentions.
func (p *parser) findParams(t *Target) {
	index := map[string]int{}
	add := func(name string) *Param {
		i, ok := index[name]
		if !ok {
			i = len(t.Params)
			index[name] = i
			t.Params = append(t.Params, Param{Name: name})
		}
		return &t.Params[i]
	}

	recipe := strings.ReplaceAll(strings.Join(t.Recipe, "\n"), "\\\n", " ")
	bound := map[string]bool{}
	for _, m := range boundRE.FindAllStringSubmatch(recipe, -1) {
		bound[m[1]] = true
	}

	seen := map[string]bool{}
	var visit func(text string)
	visit = func(text string) {
		for _, m := range referenceRE.FindAllStringSubmatch(text, -1) {
			name := m[1]
			if seen[name] || bound[name] || builtin[name] {
				continue
			}
			seen[name] = true
			v, defined := p.vars[name]
			fallback, optional := p.optional[name]
			_, inEnv := os.LookupEnv(name)
			switch {
			case optional:
				add(name).Default, _ = p.expand(fallback, 0)
			case defined:
				visit(v.raw) // BUILD = go build -X version=$(VERSION)
			case !inEnv && !p.scoped[name]:
				add(name)
			}
		}
	}
	visit(recipe)
	for _, m := range shellRefRE.FindAllStringSubmatch(recipe, -1) {
		if fallback, ok := p.optional[m[1]]; ok && !seen[m[1]] {
			seen[m[1]] = true
			add(m[1]).Default, _ = p.expand(fallback, 0)
		}
	}

	for _, m := range fallbackRE.FindAllStringSubmatch(recipe, -1) {
		if i, ok := index[m[1]]; ok && t.Params[i].Default == "" {
			t.Params[i].Default = strings.TrimSpace(m[2])
		}
	}
	for line := range strings.SplitSeq(recipe, "\n") {
		if !givesUpRE.MatchString(line) {
			continue
		}
		for _, m := range emptyTestRE.FindAllStringSubmatch(line, -1) {
			if i, ok := index[m[1]]; ok && t.Params[i].Default == "" {
				t.Params[i].Required = true
			}
		}
	}
	for _, m := range examplesRE.FindAllStringSubmatch(t.Doc, -1) {
		value := strings.TrimRight(m[2], ".:")
		param := add(m[1])
		if choices := strings.Split(value, "|"); len(choices) > 1 && !slices.Contains(choices, "") {
			param.Choices = choices
		} else if param.Example == "" {
			param.Example = value
		}
	}
}
