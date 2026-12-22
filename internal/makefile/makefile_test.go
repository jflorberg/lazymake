package makefile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func parse(t *testing.T, files map[string]string) *File {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := Parse(dir, filepath.Join(dir, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func names(f *File) []string {
	var out []string
	for _, t := range f.Targets {
		out = append(out, t.Name)
	}
	return out
}

func target(t *testing.T, f *File, name string) *Target {
	t.Helper()
	for _, x := range f.Targets {
		if x.Name == name {
			return x
		}
	}
	t.Fatalf("no target %q in %v", name, names(f))
	return nil
}

func TestDescriptionStyles(t *testing.T) {
	f := parse(t, map[string]string{"Makefile": `
inline: dep ## Inline text
	true

## named: Named text
named:

## Block text. More
## detail here.
block:

## Doc above a variable
ARGS ?=
withvar:

# Plain comment
plain:

# Detached comment

detached:

help:
	@echo "  make spaced      Spaced text"
	@echo "  make dashed    	- dashed text"
	@echo "Use make -k to keep going: make -k test"
spaced:
dashed:
`})
	for name, want := range map[string]string{
		"inline": "Inline text", "named": "Named text", "block": "Block text. More detail here.",
		"withvar": "Doc above a variable", "plain": "Plain comment", "detached": "",
		"spaced": "Spaced text", "dashed": "dashed text",
	} {
		if got := target(t, f, name).Doc; got != want {
			t.Errorf("%s: doc %q, want %q", name, got, want)
		}
	}
	if got := target(t, f, "block").Summary(); got != "Block text" {
		t.Errorf("summary %q", got)
	}
}

func TestSections(t *testing.T) {
	f := parse(t, map[string]string{"Makefile": `
a:
##@ Dev stack
b:
# =======
#  INGRESS
# =======
c:
# --- Tools ---
d:
`})
	for name, want := range map[string]string{"a": "", "b": "Dev stack", "c": "INGRESS", "d": "Tools"} {
		if got := target(t, f, name).Section; got != want {
			t.Errorf("%s: section %q, want %q", name, got, want)
		}
	}
}

func TestNamesFromVariables(t *testing.T) {
	f := parse(t, map[string]string{"Makefile": `
LEVELS := low high
BIN = $(OUT)/app
OUT = bin
LOOP = $(LOOP)
.PHONY: all $(LEVELS) $(addprefix stop-,$(LEVELS))
.DEFAULT_GOAL := high
all: $(LEVELS)
$(LEVELS):
	echo $@
$(addprefix stop-,$(LEVELS)):
	echo $@
$(BIN): main.go
$(LOOP) $(shell touch ran):
%.o: %.c
.SUFFIXES:
all: DEBUG = 1
export FOO := a:b
`})
	want := []string{"all", "low", "high", "stop-low", "stop-high", "bin/app"}
	if got := names(f); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if f.Default != "high" {
		t.Errorf("default %q", f.Default)
	}
	if !target(t, f, "stop-low").Phony {
		t.Error("stop-low should be phony")
	}
	if !target(t, f, "bin/app").Hidden() || target(t, f, "all").Hidden() {
		t.Error("only the file target should be hidden")
	}
	if got := target(t, f, "all").Deps; !reflect.DeepEqual(got, []string{"low", "high"}) {
		t.Errorf("deps %v", got)
	}
}

func TestRecipes(t *testing.T) {
	f := parse(t, map[string]string{"Makefile": "a: b; echo one\n" +
		"b:\n\techo x; \\\n  echo y\n\n\techo z\n" +
		"ifeq ($(CI),1)\nc:\n\tci\nelse\nc:\n\tlocal\nendif\n" +
		"define SCRIPT\nnot-a-target:\nendef\n" +
		"d: e \\\n  f\n"})
	if got := names(f); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("targets %v", got)
	}
	for name, want := range map[string]string{"a": "echo one", "b": "echo x; \\|  echo y|echo z", "c": "ci"} {
		if got := strings.Join(target(t, f, name).Recipe, "|"); got != want {
			t.Errorf("%s: recipe %q, want %q", name, got, want)
		}
	}
	if got := target(t, f, "d").Deps; !reflect.DeepEqual(got, []string{"e", "f"}) {
		t.Errorf("deps %v", got)
	}
}

func TestIncludes(t *testing.T) {
	f := parse(t, map[string]string{
		"Makefile": "##@ Main\ninclude *.mk\n-include missing.env\na:\n",
		"x.mk":     "include Makefile\nb: ## From x\n",
	})
	if got := names(f); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("targets %v", got)
	}
	if len(f.Sources) != 2 {
		t.Errorf("sources %v", f.Sources)
	}
	if got := target(t, f, "a").Section; got != "Main" {
		t.Errorf("section %q", got)
	}
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	if _, err := Find(dir); err == nil {
		t.Error("want an error for an empty directory")
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Find(dir); err != nil || got != "Makefile" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestSummary(t *testing.T) {
	for doc, want := range map[string]string{
		"One thing.":                       "One thing",
		"One thing. Another.":              "One thing",
		"Remove volumes incl. Go caches":   "Remove volumes incl. Go caches",
		"Needs mongodb, e.g. Docker. Slow": "Needs mongodb, e.g. Docker",
		"See .env and v1.2 here":           "See .env and v1.2 here",
	} {
		if got := (&Target{Doc: doc}).Summary(); got != want {
			t.Errorf("%q: got %q, want %q", doc, got, want)
		}
	}
}
