package makefile

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A target that asks for input can't run in the background. Often it doesn't
// even fail there: "read" gets an empty answer and the script carries on, and
// may save an empty password. So it has to be found out beforehand, by reading
// the recipe and the scripts it runs.

var (
	shellStringRE = regexp.MustCompile(`\b(?:ba|z|da)?sh\s+-\w*c\s+(?:"([^"]*)"|'([^']*)')`)
	plainQuoteRE  = regexp.MustCompile(`"([^\s"|;&<>]*)"|'([^\s'|;&<>]*)'`)
	quoteRE       = regexp.MustCompile(`"[^"]*"|'[^']*'`)
	separatorRE   = regexp.MustCompile(`&&|\|\||[;|&]`)
	leadRE        = regexp.MustCompile(`^(?:(?:if|then|do|else|elif|until|time|exec|command|builtin|sudo)\s+|[!{(]\s*|\w+=\S*\s+)+`)
	heredocRE     = regexp.MustCompile(`<<-?\s*["'\\]?(\w+)`)

	ttyInputRE     = regexp.MustCompile(`<\s*/dev/tty\b`)
	readRE         = regexp.MustCompile(`^(?:read(?:\s+-[a-zA-Z]|\s+[A-Za-z_]\w*\s*$)|select\s+\w+\s+in\b)`)
	containerRE    = regexp.MustCompile(`^(docker|podman|nerdctl|kubectl|oc)\s(?:.*\s)?(exec|run)\s(?:.*\s)?(?:-[a-zA-Z]*(?:it|ti)[a-zA-Z]*|--tty|-i\s+-t|-t\s+-i)(?:\s|$)`)
	composeExecRE  = regexp.MustCompile(`^(?:docker\s+compose|docker-compose|podman\s+compose)\s(?:.*\s)?exec\s`)
	noTerminalRE   = regexp.MustCompile(`\s(?:-T|--no-tty|--no-TTY)(?:\s|$)|\sexec\s+(?:-d|--detach)\s`)
	databaseRE     = regexp.MustCompile(`^(psql|mysql|mariadb|mongosh)(?:\s|$)`)
	databaseRunRE  = regexp.MustCompile(`\s(?:-[a-zA-Z]*[cfleV]|--command|--file|--list|--execute|--eval|--version)(?:[\s=]|$)`)
	fullScreenRE   = regexp.MustCompile(`^(vi|vim|nvim|nano|emacs|less|more|top|htop|btop|k9s|lazygit|lazydocker|passwd|visudo)(?:\s|$)`)
	pythonInputRE  = regexp.MustCompile(`(?:^|[^\w.])(?:input|getpass|getpass\.getpass)\(`)
	interpreterRE  = regexp.MustCompile(`^(?:(?:ba|z|da)?sh|source|\.|python3?)$`)
	shellShebangRE = regexp.MustCompile(`^#!.*sh\b`)
)

const maxScript = 256 * 1024 // larger files are not scripts anyone wrote

// findInput fills in Input for every target, and returns the scripts it read.
func (p *parser) findInput() []string {
	in := &inputFinder{seen: map[string]string{}}
	own, runs := map[string]string{}, map[string][]string{}
	for name, t := range p.targets {
		own[name] = in.recipe(p, t)
		_, runs[name] = p.inspect(t)
	}
	for name, t := range p.targets {
		seen := map[string]bool{}
		var visit func(string) string
		visit = func(n string) string {
			if seen[n] {
				return ""
			}
			seen[n] = true
			if own[n] != "" {
				return own[n]
			}
			for _, next := range runs[n] {
				if found := visit(next); found != "" {
					return found
				}
			}
			return ""
		}
		t.Input = visit(name)
	}
	slices.Sort(in.scripts)
	return in.scripts
}

type inputFinder struct {
	seen    map[string]string // what each script asks with
	scripts []string
}

func (in *inputFinder) recipe(p *parser, t *Target) string {
	recipe := strings.ReplaceAll(strings.Join(t.Recipe, "\n"), "\\\n", " ")
	for line := range strings.SplitSeq(recipe, "\n") {
		line = strings.NewReplacer("$@", t.Name, "$(@)", t.Name).Replace(line)
		line, _ = p.expand(line, 0)
		if found := in.line(strings.TrimLeft(line, "@-+ \t"), p.dir, ""); found != "" {
			return found
		}
	}
	return ""
}

// line returns what in a line of shell asks for input, or "". self is the
// script the line is in, or "" for a recipe.
func (in *inputFinder) line(line, dir, self string) string {
	if strings.HasPrefix(strings.TrimSpace(line), "#") {
		return ""
	}
	line = shellStringRE.ReplaceAllString(line, "$1$2")
	line = plainQuoteRE.ReplaceAllString(line, "$1$2")
	line = quoteRE.ReplaceAllString(line, `""`)

	start, piped := 0, false
	for _, at := range append(separatorRE.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
		command := leadRE.ReplaceAllString(strings.TrimSpace(line[start:at[0]]), "")
		// Input that comes from a pipe or a file is not asked for.
		fed := piped || strings.Contains(command, "<") && !ttyInputRE.MatchString(command)
		piped, start = line[at[0]:at[1]] == "|", at[1]

		if to, ok := strings.CutPrefix(command, "cd "); ok {
			if to = strings.TrimSpace(to); !filepath.IsAbs(to) {
				to = filepath.Join(dir, to)
			}
			dir = to
			continue
		}
		if fed {
			continue
		}
		if found := asks(command); found != "" {
			return found
		}
		if path, arg, sure := script(command); path != "" {
			path = locate(path, dir, self)
			if found := in.file(path, arg, dir, sure); found != "" {
				return found
			}
		}
	}
	return ""
}

func asks(command string) string {
	command = strings.TrimSpace(ttyInputRE.ReplaceAllString(command, ""))
	switch {
	case readRE.MatchString(command):
		return strings.Fields(command)[0]
	case composeExecRE.MatchString(command):
		if !noTerminalRE.MatchString(command) {
			return "docker compose exec"
		}
	case containerRE.MatchString(command):
		m := containerRE.FindStringSubmatch(command)
		return m[1] + " " + m[2] + " -it"
	case databaseRE.MatchString(command):
		if !databaseRunRE.MatchString(command) {
			return strings.Fields(command)[0]
		}
	case fullScreenRE.MatchString(command):
		return strings.Fields(command)[0]
	}
	return ""
}

// script returns the script a command runs, if it runs one, and its first
// argument, which is often a subcommand. sure means that it is run by a shell
// or Python by name.
func script(command string) (path, arg string, sure bool) {
	words := strings.Fields(command)
	if len(words) == 0 {
		return "", "", false
	}
	if interpreterRE.MatchString(words[0]) {
		sure = true
		words = words[1:]
		for len(words) > 0 && strings.HasPrefix(words[0], "-") {
			if words[0] == "-c" || words[0] == "-m" {
				return "", "", false
			}
			words = words[1:]
		}
	}
	if len(words) == 0 || !sure && !strings.Contains(words[0], "/") && words[0] != "$0" {
		return "", "", false
	}
	if len(words) > 1 {
		arg = words[1]
	}
	return words[0], arg, sure
}

// locate finds the file a script is called by. Scripts often start themselves
// again, or one next to them, by way of a variable: "$ROOT/scripts/ops.sh".
func locate(path, dir, self string) string {
	if self != "" {
		if path == "$0" || path == "${0}" || strings.HasPrefix(path, "${BASH_SOURCE") {
			return self
		}
		if name := filepath.Base(path); strings.Contains(path, "$") && !strings.Contains(name, "$") {
			return filepath.Join(filepath.Dir(self), name)
		}
	}
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// file returns what in a script asks for input when it is run with arg as its
// first argument, and where.
func (in *inputFinder) file(path, arg, dir string, sure bool) string {
	if strings.ContainsAny(path, "$`*") {
		return ""
	}
	key := path + " " + arg
	if found, ok := in.seen[key]; ok {
		return found
	}
	in.seen[key] = "" // also stops scripts that run each other
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScript {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := string(data)
	first, _, _ := strings.Cut(text, "\n")
	python := strings.HasSuffix(path, ".py") || strings.HasPrefix(first, "#!") && strings.Contains(first, "python")
	if !python && !sure && !shellShebangRE.MatchString(first) && !strings.HasSuffix(path, ".sh") {
		return ""
	}
	if !slices.Contains(in.scripts, path) {
		in.scripts = append(in.scripts, path)
	}

	found := ""
	if python {
		for i, line := range strings.Split(text, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "#") && pythonInputRE.MatchString(line) {
				found = fmt.Sprintf("%s line %d", filepath.Base(path), i+1)
				break
			}
		}
	} else {
		found = in.shell(text, path, arg, dir)
	}
	in.seen[key] = found
	return found
}

var (
	functionRE = regexp.MustCompile(`^\s*(?:function\s+)?([A-Za-z_][\w:-]*)\s*\(\)\s*[{(]?(.*)$`)
	dispatchRE = regexp.MustCompile(`^\s*case\s+"?\$\{?(?:1|cmd|command|action|subcommand)\b`)
	branchRE   = regexp.MustCompile(`^\s*\(?([^()$` + "`" + `]+)\)(.*)$`)
	caseRE     = regexp.MustCompile(`^\s*case\s`)
	esacRE     = regexp.MustCompile(`(?:^|[\s;])esac\b`)
	callRE     = regexp.MustCompile(`(?:^|[;|&({!])\s*(?:(?:then|do|else|elif|if|while|until|time|!|\w+=\S*)\s+)*([A-Za-z_][\w:-]*)`)
)

// shellLine is a line of a script, with its place in it.
type shellLine struct {
	text   string
	number int
	branch string // pattern of the "case $1" branch it is in, or ""
}

// shell follows a script from its first line into the functions it calls, and
// in a "case $1 in" only into the branch for arg. Scripts with subcommands
// would otherwise ask for all of them if one does.
func (in *inputFinder) shell(text, path, arg, dir string) string {
	functions := map[string][]shellLine{} // "" has what is outside functions

	lines := strings.Split(text, "\n")
	function, branch, heredoc := "", "", ""
	depth := 0 // of case statements inside the dispatching one, itself included
	for i := 0; i < len(lines); i++ {
		number, line := i+1, lines[i]
		if heredoc != "" {
			if strings.TrimSpace(line) == heredoc {
				heredoc = ""
			}
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
			i++
			line = strings.TrimSuffix(line, `\`) + " " + lines[i]
		}
		if m := heredocRE.FindStringSubmatch(strings.ReplaceAll(line, "<<<", "< ")); m != nil {
			heredoc = m[1]
		}

		if m := functionRE.FindStringSubmatch(line); m != nil && function == "" {
			functions[m[1]] = append(functions[m[1]], shellLine{text: m[2], number: number})
			if !strings.HasSuffix(strings.TrimSpace(line), "}") {
				function = m[1]
			}
			continue
		}
		if function != "" && (strings.HasPrefix(line, "}") || strings.HasPrefix(line, ")")) {
			function, branch, depth = "", "", 0
			continue
		}

		switch {
		case depth == 0 && dispatchRE.MatchString(line):
			depth = 1
		case depth > 0 && caseRE.MatchString(line) && !esacRE.MatchString(line):
			depth++
		case depth > 0 && esacRE.MatchString(line) && !caseRE.MatchString(line):
			if depth--; depth == 0 {
				branch = ""
			}
		case depth == 1 && branch == "":
			if m := branchRE.FindStringSubmatch(line); m != nil {
				branch, line = strings.TrimSpace(m[1]), m[2]
			}
		}
		functions[function] = append(functions[function], shellLine{line, number, branch})
		if depth == 1 && strings.Contains(line, ";;") {
			branch = ""
		}
	}

	visited := map[string]bool{}
	var visit func(string) string
	visit = func(function string) string {
		if visited[function] {
			return ""
		}
		visited[function] = true
		for _, l := range functions[function] {
			if l.branch != "" && !takesBranch(l.branch, arg) {
				continue
			}
			if found := in.line(l.text, dir, path); found != "" {
				if !strings.Contains(found, " line ") {
					found = fmt.Sprintf("%s line %d", filepath.Base(path), l.number)
				}
				return found
			}
			for _, m := range callRE.FindAllStringSubmatch(l.text, -1) {
				if _, ok := functions[m[1]]; ok {
					if found := visit(m[1]); found != "" {
						return found
					}
				}
			}
		}
		return ""
	}
	return visit("")
}

// takesBranch reports whether a case pattern can match the argument.
func takesBranch(pattern, arg string) bool {
	if strings.Contains(arg, "$") {
		return true // not known
	}
	for part := range strings.SplitSeq(pattern, "|") {
		part = strings.Trim(strings.TrimSpace(part), `"'`)
		if ok, err := filepath.Match(part, arg); part != "*" && (ok || err != nil) {
			return true
		}
	}
	return false // "*" is where scripts explain how they are used
}
