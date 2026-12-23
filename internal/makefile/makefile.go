// Package makefile reads the targets of a Makefile without running make.
//
// "make -qp" would be more exact, but it runs every $(shell ...) and may even
// rebuild included files. Opening a UI must not have side effects, so the file
// is read as text instead. Names that can't be worked out that way are left out.
package makefile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Target is one runnable make target.
type Target struct {
	Name    string
	Doc     string // full description, may be empty
	Section string // heading the target is listed under, may be empty
	Deps    []string
	Recipe  []string // recipe lines as written, without the leading tab
	Phony   bool
	Params  []Param  // variables it can be given
	Input   string   // what in it asks for input, such as "read"; empty when nothing does
	Dangers []Danger // things it does, itself or through others, that can't be undone
	File    string
	Line    int
}

// sentenceRE finds the end of a sentence. The two letters before the full stop
// and the capital after it keep "e.g. make" and "incl. caches" in one piece.
var sentenceRE = regexp.MustCompile(`[^\s.][^\s.]\.\s+\p{Lu}`)

// Summary returns the first sentence of the description.
func (t *Target) Summary() string {
	for _, at := range sentenceRE.FindAllStringIndex(t.Doc, -1) {
		dot := at[0] + strings.IndexByte(t.Doc[at[0]:], '.')
		if !strings.HasSuffix(t.Doc[:dot], " incl") {
			return t.Doc[:dot]
		}
	}
	return strings.TrimSuffix(t.Doc, ".")
}

// Hidden reports whether the target looks like a file make builds along the
// way rather than something a person runs by name.
func (t *Target) Hidden() bool {
	return !t.Phony && t.Doc == "" && strings.ContainsAny(t.Name, "/.")
}

// File is a parsed Makefile with everything it includes.
type File struct {
	Path    string
	Targets []*Target
	Default string   // target that a plain "make" runs
	Sources []string // every file read, the Makefile first, and scripts last
}

// Find returns the name of the Makefile make would use in dir.
func Find(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	// Compare listed names: on a case-insensitive disk "makefile" would
	// otherwise also match "Makefile".
	for _, want := range []string{"GNUmakefile", "makefile", "Makefile"} {
		for _, e := range entries {
			if e.Name() == want && !e.IsDir() {
				return want, nil
			}
		}
	}
	return "", fmt.Errorf("no Makefile in %s", dir)
}

// Parse reads the Makefile at path. Includes are resolved against dir, the
// directory make runs in.
func Parse(dir, path string) (*File, error) {
	p := &parser{
		dir:     dir,
		vars:    map[string]variable{},
		targets: map[string]*Target{},
		phony:   map[string]bool{},
		named:   map[string]string{},
		help:    map[string]string{},

		optional: map[string]string{},
		scoped:   map[string]bool{},
	}
	p.vars["CURDIR"] = variable{value: dir, final: true}
	p.vars["MAKE"] = variable{value: "make", final: true}
	if err := p.file(path); err != nil {
		return nil, err
	}

	f := &File{Path: path, Sources: p.sources}
	for _, name := range p.order {
		t := p.targets[name]
		t.Phony = p.phony[name]
		if d := p.named[name]; d != "" {
			t.Doc = d
		} else if t.Doc == "" {
			t.Doc = p.help[name]
		}
		f.Targets = append(f.Targets, t)
	}
	// These need every description and variable in place.
	p.findDangers()
	f.Sources = append(f.Sources, p.findInput()...)
	for _, t := range f.Targets {
		p.findParams(t)
	}
	if goal, ok := p.lookup(".DEFAULT_GOAL", 0); ok && goal != "" {
		f.Default = goal
	} else if len(f.Targets) > 0 {
		f.Default = f.Targets[0].Name
	}
	return f, nil
}

type variable struct {
	value string
	raw   string // as written, with references
	final bool   // value is already expanded (:=)
}

type parser struct {
	dir     string
	vars    map[string]variable
	targets map[string]*Target
	order   []string
	phony   map[string]bool
	named   map[string]string // from "## target: text" comments
	help    map[string]string // from "make target  text" lines in a help recipe
	sources []string

	optional map[string]string // variables set with ?=, and their defaults
	scoped   map[string]bool   // variables set for some targets, or by define
}

var (
	assignRE     = regexp.MustCompile(`^\s*((?:export|override|private)\s+)*([^\s:#=?+!]+)\s*(:{0,3}=|\?=|\+=|!=)\s*(.*)$`)
	includeRE    = regexp.MustCompile(`^\s*[-s]?include\s+(.*)$`)
	targetVarRE  = regexp.MustCompile(`^\s*((export|override|private)\s+)*([^\s:#=?+!]+)\s*(:{0,3}=|\?=|\+=|!=)`)
	directiveRE  = regexp.MustCompile(`^\s*(ifeq|ifneq|ifdef|ifndef|else|endif|export|unexport|undefine|vpath|load|-load)\b`)
	defineRE     = regexp.MustCompile(`^\s*((export|override)\s+)*define\b`)
	defineNameRE = regexp.MustCompile(`\bdefine\s+([^\s:=?+]+)`)
	endefRE      = regexp.MustCompile(`^\s*endef\b`)
	namedDocRE   = regexp.MustCompile(`^([A-Za-z0-9][\w./%-]*)\s*:\s+(.+)$`)
	helpLineRE   = regexp.MustCompile(`\bmake\s+([A-Za-z0-9][\w.-]*)(?:\s{2,}|\s*\t\s*|\s+-\s)[\s-]*([^\s"'].*)$`)
	ruleLineRE   = regexp.MustCompile(`^#+\s*[-=#*~_─═]{3,}\s*$`)
	inlineHeadRE = regexp.MustCompile(`^#+\s*[-=#*~─═]{2,}\s*(\S.*?)\s*[-=#*~─═]{2,}\s*$`)
)

func (p *parser) file(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	p.sources = append(p.sources, path)

	var (
		lines   = strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
		section string
		doc     []string  // pending "##" comment block
		note    []string  // pending "#" comment block, must touch the target
		current []*Target // targets the next recipe lines belong to
		fresh   []bool    // whether that rule supplies each target's recipe
	)
	addRecipe := func(line string) {
		for i, t := range current {
			if fresh[i] {
				t.Recipe = append(t.Recipe, line)
			}
		}
		if m := helpLineRE.FindStringSubmatch(line); m != nil && strings.Contains(line, "echo") {
			text := strings.TrimRight(m[2], " \t\"';\\")
			if _, seen := p.help[m[1]]; !seen && text != "" {
				p.help[m[1]] = text
			}
		}
	}

	for i := 0; i < len(lines); i++ {
		line, number := lines[i], i+1

		if strings.HasPrefix(line, "\t") && len(current) > 0 {
			addRecipe(strings.TrimPrefix(line, "\t"))
			// A continued recipe line need not start with a tab.
			for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
				i++
				line = lines[i]
				addRecipe(strings.TrimPrefix(line, "\t"))
			}
			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			doc, note = nil, nil
			continue
		}

		if strings.HasPrefix(trimmed, "#") {
			if title, ok := strings.CutPrefix(trimmed, "##@"); ok {
				section, doc, note = strings.TrimSpace(title), nil, nil
				continue
			}
			if ruleLineRE.MatchString(trimmed) {
				// A banner: rule, title, rule.
				if i+2 < len(lines) && ruleLineRE.MatchString(strings.TrimSpace(lines[i+2])) {
					if title := commentText(lines[i+1]); title != "" {
						section = title
						i += 2
					}
				}
				doc, note = nil, nil
				continue
			}
			if m := inlineHeadRE.FindStringSubmatch(trimmed); m != nil {
				section, doc, note = m[1], nil, nil
				continue
			}
			text := commentText(trimmed)
			if strings.HasPrefix(trimmed, "##") {
				if m := namedDocRE.FindStringSubmatch(text); m != nil {
					p.named[m[1]] = m[2]
				}
				doc = append(doc, text)
			} else {
				note = append(note, text)
			}
			continue
		}

		for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
			i++
			line = strings.TrimSuffix(line, `\`) + " " + strings.TrimSpace(lines[i])
		}

		if defineRE.MatchString(line) {
			if m := defineNameRE.FindStringSubmatch(line); m != nil {
				p.scoped[m[1]] = true
			}
			for i+1 < len(lines) && !endefRE.MatchString(lines[i]) {
				i++
			}
			doc, note = nil, nil
			continue
		}
		if m := assignRE.FindStringSubmatch(line); m != nil {
			p.assign(m[2], m[3], stripComment(m[4]))
			note, current = nil, nil
			continue
		}
		if m := includeRE.FindStringSubmatch(line); m != nil {
			p.include(stripComment(m[1]))
			doc, note, current = nil, nil, nil
			continue
		}
		if directiveRE.MatchString(line) {
			// Both branches of a conditional are read, and a recipe can
			// continue after one, so current is kept.
			note = nil
			continue
		}

		left, right, ok := splitRule(line)
		if !ok {
			current, doc, note = nil, nil, nil
			continue
		}
		if m := targetVarRE.FindStringSubmatch(right); m != nil { // "target: VAR = value"
			p.scoped[m[3]] = true
			current = nil
			continue
		}

		right, inlineDoc := cutComment(right)
		right, inlineRecipe, hasRecipe := strings.Cut(right, ";")
		deps := p.words(right)
		current, fresh = nil, nil
		for _, name := range p.words(left) {
			if name == ".PHONY" {
				for _, d := range deps {
					p.phony[d] = true
				}
				continue
			}
			if strings.HasPrefix(name, ".") || strings.ContainsAny(name, "%$()") {
				continue
			}
			t := p.targets[name]
			if t == nil {
				t = &Target{Name: name, Section: section, File: path, Line: number}
				p.targets[name] = t
				p.order = append(p.order, name)
			}
			t.Deps = appendNew(t.Deps, deps)
			if strings.Contains(name, "/") {
				note = nil // a remark on a file rule, not a description
			}
			if t.Doc == "" {
				t.Doc = pickDoc(inlineDoc, doc, note)
			}
			current = append(current, t)
			fresh = append(fresh, len(t.Recipe) == 0)
		}
		if hasRecipe && strings.TrimSpace(inlineRecipe) != "" {
			addRecipe(strings.TrimSpace(inlineRecipe))
		}
		doc, note = nil, nil
	}
	return nil
}

func pickDoc(inline string, doc, note []string) string {
	for _, d := range []string{inline, strings.Join(doc, " "), strings.Join(note, " ")} {
		if d = strings.TrimSpace(d); d != "" {
			return d
		}
	}
	return ""
}

func (p *parser) include(args string) {
	for _, name := range p.words(args) {
		if !filepath.IsAbs(name) {
			name = filepath.Join(p.dir, name)
		}
		matches, _ := filepath.Glob(name)
		for _, m := range matches {
			if !slices.Contains(p.sources, m) {
				_ = p.file(m) // an unreadable include is make's to report
			}
		}
	}
}

func (p *parser) assign(name, op, value string) {
	old, exists := p.vars[name]
	raw := value
	switch op {
	case "?=":
		if exists {
			return
		}
		p.optional[name] = value
		if _, env := os.LookupEnv(name); env {
			return
		}
		p.vars[name] = variable{value: value, raw: raw}
	case "+=":
		if old.final {
			value, _ = p.expand(value, 0)
		}
		p.vars[name] = variable{value: strings.TrimSpace(old.value + " " + value), raw: old.raw + " " + raw, final: old.final}
	case "!=":
		p.vars[name] = variable{value: "$(shell " + value + ")", raw: raw}
	case "=":
		p.vars[name] = variable{value: value, raw: raw}
	default: // := and friends
		if v, ok := p.expand(value, 0); ok {
			p.vars[name] = variable{value: v, raw: raw, final: true}
		} else {
			p.vars[name] = variable{value: value, raw: raw}
		}
	}
}

const maxDepth = 20 // guards against variables that refer to themselves

func (p *parser) lookup(name string, depth int) (string, bool) {
	v, ok := p.vars[name]
	if !ok {
		return os.Getenv(name), true // make expands unknown names to nothing
	}
	if v.final {
		return v.value, true
	}
	return p.expand(v.value, depth+1)
}

// expand replaces variable references. References it can't work out are left
// as they are, and ok is false.
func (p *parser) expand(s string, depth int) (out string, ok bool) {
	if depth > maxDepth {
		return s, false
	}
	var b strings.Builder
	ok = true
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		start := i
		i++
		var ref string
		switch s[i] {
		case '$':
			b.WriteByte('$')
			continue
		case '(', '{':
			end := closing(s, i)
			if end < 0 {
				b.WriteString(s[start:])
				return b.String(), false
			}
			ref, i = s[i+1:end], end
		default:
			ref = s[i : i+1]
		}
		if v, good := p.reference(ref, depth); good {
			b.WriteString(v)
		} else {
			b.WriteString(s[start : i+1])
			ok = false
		}
	}
	return b.String(), ok
}

func (p *parser) reference(ref string, depth int) (string, bool) {
	fn, args, isCall := strings.Cut(ref, " ")
	if !isCall {
		if strings.ContainsAny(ref, "$:@<^*?+|") {
			return "", false
		}
		return p.lookup(ref, depth)
	}
	if fn != "addprefix" && fn != "addsuffix" {
		return "", false
	}
	affix, list, found := strings.Cut(args, ",")
	if !found {
		return "", false
	}
	affix, ok1 := p.expand(strings.TrimSpace(affix), depth+1)
	list, ok2 := p.expand(list, depth+1)
	words := strings.Fields(list)
	for i, w := range words {
		if fn == "addprefix" {
			words[i] = affix + w
		} else {
			words[i] = w + affix
		}
	}
	return strings.Join(words, " "), ok1 && ok2
}

// words expands s and splits it at spaces.
func (p *parser) words(s string) []string {
	s, _ = p.expand(s, 0)
	var out []string
	for i := 0; i < len(s); {
		if s[i] == ' ' || s[i] == '\t' {
			i++
			continue
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			// Keep an unexpanded $(shell a b) together as one word.
			if s[i] == '$' && i+1 < len(s) && (s[i+1] == '(' || s[i+1] == '{') {
				if end := closing(s, i+1); end > 0 {
					i = end
				}
			}
			i++
		}
		out = append(out, s[start:i])
	}
	return out
}

// closing returns the index of the bracket that closes the one at s[open].
func closing(s string, open int) int {
	left, right := s[open], byte(')')
	if left == '{' {
		right = '}'
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case left:
			depth++
		case right:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitRule splits "targets: rest" at the colon that isn't inside $(...).
func splitRule(line string) (left, right string, ok bool) {
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '#', '=':
			return "", "", false
		case '$':
			if i+1 < len(line) && (line[i+1] == '(' || line[i+1] == '{') {
				if end := closing(line, i+1); end > 0 {
					i = end
				}
			}
		case ':':
			left = strings.TrimSuffix(line[:i], "&") // grouped targets, "a b &: c"
			return left, strings.TrimPrefix(line[i+1:], ":"), strings.TrimSpace(left) != ""
		}
	}
	return "", "", false
}

func cutComment(s string) (before, comment string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && (i == 0 || s[i-1] != '\\') {
			return s[:i], commentText(s[i:])
		}
	}
	return s, ""
}

func stripComment(s string) string {
	s, _ = cutComment(s)
	return strings.TrimSpace(s)
}

func commentText(s string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(s), "#"))
}

func appendNew(list, more []string) []string {
	for _, m := range more {
		if !slices.Contains(list, m) {
			list = append(list, m)
		}
	}
	return list
}
