package makefile

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Danger is something a target does that can't be undone.
type Danger struct {
	Target  string // the target that does it: this one, or one it runs
	Why     string // such as "deletes Docker volumes"
	Command string // the command, with variables filled in; may be empty
}

// commandRules apply to one shell command at a time.
var commandRules = []struct {
	re  *regexp.Regexp
	why string
}{
	{regexp.MustCompile(`\bcompose\b.*\sdown\b.*\s(-v|--volumes)(\s|$)`), "deletes Docker volumes"},
	{regexp.MustCompile(`\b(docker|podman)\s+volume\s+(rm|remove|prune)\b`), "deletes Docker volumes"},
	{regexp.MustCompile(`\b(docker|podman)\s+system\s+prune\b`), "deletes unused Docker data"},
	{regexp.MustCompile(`\bgit\b.*\sreset\s.*--hard\b`), "discards uncommitted changes"},
	{regexp.MustCompile(`\bgit\b.*\sclean\s.*(-[a-zA-Z]*f|--force)`), "deletes untracked files"},
	{regexp.MustCompile(`\bgit\b.*\spush\s(.*\s)?(-f|--force|--force-with-lease\S*)(\s|$)`), "overwrites remote history"},
	{regexp.MustCompile(`\b(terraform|tofu|terragrunt)\b.*\sdestroy\b`), "destroys infrastructure"},
	{regexp.MustCompile(`\bkubectl\b.*\sdelete\s`), "deletes Kubernetes resources"},
	{regexp.MustCompile(`\bhelm\b.*\s(uninstall|delete)\s`), "uninstalls a Helm release"},
	{regexp.MustCompile(`(^|\s)dropdb\s`), "drops a database"},
	{regexp.MustCompile(`(^|\s)mkfs(\.\w+)?\s|\bdd\s.*\bof=/dev/`), "overwrites a disk"},
}

var (
	// sqlRE applies to a whole line, since SQL is often piped from echo.
	sqlRE     = regexp.MustCompile(`(?i)\b(drop\s+(database|schema|table)|truncate\s+table)\b`)
	markedRE  = regexp.MustCompile(`\b(DESTRUCTIVE|DANGER|DANGEROUS)\b`)
	commandRE = regexp.MustCompile(`&&|\|\||[;|\n]`)
	printRE   = regexp.MustCompile(`^(echo|printf)\b`)
	subMakeRE = regexp.MustCompile(`(^|\s)g?make\s+(.*)$`)
)

// findDangers fills in Dangers for every target. It runs when all variables
// are known, because make expands recipes last as well.
func (p *parser) findDangers() {
	own := map[string][]Danger{}
	runs := map[string][]string{}
	for name, t := range p.targets {
		own[name], runs[name] = p.inspect(t)
	}
	for name, t := range p.targets {
		seen := map[string]bool{}
		var visit func(string)
		visit = func(n string) {
			if seen[n] {
				return
			}
			seen[n] = true
			t.Dangers = append(t.Dangers, own[n]...)
			for _, next := range runs[n] {
				visit(next)
			}
		}
		visit(name)
	}
}

// inspect returns what t itself does that is dangerous, and which other
// targets of this Makefile it runs.
func (p *parser) inspect(t *Target) (dangers []Danger, runs []string) {
	add := func(why, command string) {
		d := Danger{Target: t.Name, Why: why, Command: command}
		if !slices.Contains(dangers, d) {
			dangers = append(dangers, d)
		}
	}
	runs = append(runs, t.Deps...)

	recipe := strings.ReplaceAll(strings.Join(t.Recipe, "\n"), "\\\n", " ")
	for line := range strings.SplitSeq(recipe, "\n") {
		line = strings.NewReplacer("$@", t.Name, "$(@)", t.Name).Replace(line)
		line, _ = p.expand(line, 0)
		line = strings.TrimLeft(line, "@-+ \t")
		if strings.HasPrefix(line, "#") {
			continue
		}
		if sqlRE.MatchString(line) && (!printRE.MatchString(line) || strings.Contains(line, "|")) {
			add("drops database data", tidy(line))
		}
		for _, command := range commandRE.Split(line, -1) {
			command = tidy(command)
			if printRE.MatchString(command) {
				continue
			}
			for _, rule := range commandRules {
				if rule.re.MatchString(command) {
					add(rule.why, command)
				}
			}
			if why := p.removes(command); why != "" {
				add(why, command)
			}
			// A make in another directory has other targets.
			if m := subMakeRE.FindStringSubmatch(command); m != nil && !strings.Contains(line, "cd ") {
				words := strings.Fields(m[2])
				if !slices.ContainsFunc(words, otherMakefile) {
					runs = append(runs, words...)
				}
			}
		}
	}
	if len(dangers) == 0 && markedRE.MatchString(t.Doc) {
		add("is marked "+markedRE.FindString(t.Doc), "")
	}
	return dangers, runs
}

func otherMakefile(word string) bool {
	return strings.HasPrefix(word, "-C") || strings.HasPrefix(word, "-f") ||
		strings.HasPrefix(word, "--directory") || strings.HasPrefix(word, "--file") ||
		strings.HasPrefix(word, "--makefile")
}

func tidy(command string) string { return strings.Join(strings.Fields(command), " ") }

// removes says what is wrong with a recursive rm, or returns "". Deleting a
// build directory inside the project is everyday work and passes.
func (p *parser) removes(command string) string {
	words := strings.Fields(command)
	at := slices.IndexFunc(words, func(w string) bool { return strings.TrimLeft(w, "({'\"`") == "rm" || w == "/bin/rm" })
	if at < 0 {
		return ""
	}
	if at > 0 && slices.Contains([]string{"docker", "podman", "git", "volume", "container", "image", "network", "compose"}, words[at-1]) {
		return ""
	}
	recursive := false
	var paths []string
	for _, w := range words[at+1:] {
		switch {
		case w == "--recursive", strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsAny(w, "rR"):
			recursive = true
		case strings.HasPrefix(w, "-"), strings.Contains(w, ">"):
		default:
			paths = append(paths, strings.Trim(w, `'"(){}`))
		}
	}
	if !recursive {
		return ""
	}
	for _, path := range paths {
		switch {
		case strings.ContainsAny(path, "$`"):
			return "deletes a path only known when it runs"
		case strings.HasPrefix(path, "~"):
			return "deletes files outside the project"
		}
		full := path
		if !filepath.IsAbs(full) {
			full = filepath.Join(p.dir, path)
		}
		full = filepath.Clean(full)
		rel, err := filepath.Rel(p.dir, full)
		switch {
		case err != nil || rel == ".." || strings.HasPrefix(rel, "../"):
			if filepath.IsAbs(path) && strings.HasPrefix(full, "/tmp/") {
				continue // written out in full, so clearly meant as scratch space
			}
			return "deletes files outside the project"
		case rel == "." || rel == "*":
			return "deletes the whole project"
		case rel == ".git":
			return "deletes the git history"
		}
	}
	return ""
}
