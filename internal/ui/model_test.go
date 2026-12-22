package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jflorberg/lazymake/internal/makefile"
	"github.com/jflorberg/lazymake/internal/runner"
)

const sample = `
##@ Servers
api: ## Start the API
	@echo listening; exec sleep 60
web: ## Start the web app
	@echo ready; exec sleep 60
##@ Tools
greet: ## Say hello
	@echo "hello $(name)"
long:
	@seq 1 300
tty:
	@echo the input device is not a TTY; exit 1
bin/app: x
wipe:
	@echo wiped "$(name)"; : git clean -fdx
all-gone: wipe
`

func open(t *testing.T, width, height int) *Model {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "Makefile")
	if err := os.WriteFile(path, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := makefile.Parse(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	r := runner.New("make", dir)
	t.Cleanup(r.StopAll)
	m := New(file, r)
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

var special = map[string]tea.KeyPressMsg{
	"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab},
	"down": {Code: tea.KeyDown}, "backspace": {Code: tea.KeyBackspace},
	"pgup": {Code: tea.KeyPgUp}, "ctrl+c": {Code: 'c', Mod: tea.ModCtrl},
}

func press(m *Model, keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		msg, ok := special[k]
		if !ok {
			msg = tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
		}
		_, cmd = m.Update(msg)
	}
	return cmd
}

func screen(m *Model) string { return ansi.Strip(m.View().Content) }

func waitFor(t *testing.T, m *Model, text string) {
	t.Helper()
	for range 250 {
		if strings.Contains(screen(m), text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never saw %q:\n%s", text, screen(m))
}

func TestScreenAlwaysFits(t *testing.T) {
	m := open(t, 100, 20)
	press(m, "enter")
	waitFor(t, m, "listening")
	for _, size := range [][2]int{{100, 20}, {70, 10}, {69, 24}, {24, 8}, {200, 60}, {10, 3}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, key := range []string{"tab", "z", "z", "?", "?", "v", "v", "/", "esc", "tab"} {
			press(m, key)
			lines := strings.Split(m.View().Content, "\n")
			if size[0] >= minWidth && size[1] >= minHeight && len(lines) != size[1] {
				t.Errorf("%v after %s: %d lines", size, key, len(lines))
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > size[0] && size[0] >= minWidth {
					t.Errorf("%v after %s: line is %d wide: %q", size, key, w, ansi.Strip(l))
				}
			}
		}
	}
}

func TestRunSeveralAndQuit(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "enter", "j", "enter")
	waitFor(t, m, "ready")
	press(m, "k")
	waitFor(t, m, "listening")
	if n := len(m.runner.Active()); n != 2 {
		t.Fatalf("%d active", n)
	}

	press(m, "q")
	waitFor(t, m, "Stop 2 running and quit?")
	press(m, "n")
	if n := len(m.runner.Active()); n != 2 {
		t.Fatalf("answering no left %d active", n)
	}
	cmd := press(m, "q", "y")
	if _, ok := cmd().(stoppedMsg); !ok || len(m.runner.Active()) != 0 {
		t.Error("everything should have been stopped")
	}
}

func TestStopAndRerun(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "enter")
	first := m.runner.Get("api")
	m.Update(press(m, "r")())
	second := m.runner.Get("api")
	if first == second || first.Active() || !second.Active() {
		t.Error("r should replace the run")
	}
	press(m, "x")
	<-second.Done()
	waitFor(t, m, "stopped")
}

func TestArguments(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "/", "g", "r", "e", "e", "t", "enter", "a")
	m.Update(tea.PasteMsg{Content: `name="big world"`})
	press(m, "enter")
	waitFor(t, m, "hello big world")
	<-m.runner.Get("greet").Done()
	press(m, "r")
	waitFor(t, m, "hello big world")
	<-m.runner.Get("greet").Done()
	press(m, "enter") // a plain run drops the arguments
	<-m.runner.Get("greet").Done()
	if got := strings.TrimSpace(m.runner.Get("greet").Log.Tail(1)); got != "hello" {
		t.Errorf("got %q", got)
	}
}

func TestFilterAndHiddenTargets(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "/", "s", "e", "r", "v", " ", "w", "e", "b")
	if got := m.visible(); len(got) != 1 || m.selected != "web" {
		t.Errorf("filter gave %d targets, selected %q", len(got), m.selected)
	}
	press(m, "esc")
	if strings.Contains(screen(m), "bin/app") {
		t.Error("bin/app should be hidden")
	}
	press(m, ".")
	if !strings.Contains(screen(m), "bin/app") {
		t.Error("bin/app should be shown")
	}
	press(m, "/", "q", "q", "q", "enter", "enter", "x", "r", "j", "v") // nothing selected
	if !strings.Contains(screen(m), "no match") {
		t.Error("want no match")
	}
}

func TestScrolling(t *testing.T) {
	m := open(t, 100, 24) // 20 rows of output
	press(m, "/", "l", "o", "n", "g", "enter", "enter")
	waitFor(t, m, "300")
	<-m.runner.Get("long").Done()
	press(m, "pgup")
	waitFor(t, m, "10 more below")
	press(m, "tab", "g")
	if s := screen(m); !strings.Contains(s, "280 more below") {
		t.Errorf("not at the top:\n%s", s)
	}
	press(m, "G")
	if len(m.scrolls) != 0 {
		t.Error("the end should be followed again")
	}
}

func TestTerminalHint(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "/", "t", "t", "y", "enter", "enter")
	waitFor(t, m, "press t")
}

func TestReload(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "j")
	if err := os.WriteFile(m.file.Path, []byte("fresh:\nweb:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(m.file.Path, later, later); err != nil {
		t.Fatal(err)
	}
	m.Update(tickMsg{})
	if !strings.Contains(screen(m), "fresh") || m.selected != "web" {
		t.Errorf("selected %q:\n%s", m.selected, screen(m))
	}
}

func TestSelectionStaysInView(t *testing.T) {
	var text strings.Builder
	for i := range 80 {
		fmt.Fprintf(&text, "##@ Section %d\ntarget-%d:\n", i/5, i)
	}
	m := open(t, 100, 24)
	if err := os.WriteFile(m.file.Path, []byte(text.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	m.stamps = nil
	m.Update(tickMsg{})
	for _, key := range []string{"j", "k"} {
		for range 80 {
			press(m, key)
			list := strings.Join(m.listBox(22), "\n")
			if !strings.Contains(ansi.Strip(list), " "+m.selected+" ") {
				t.Fatalf("%s is out of view", m.selected)
			}
		}
	}
}

func TestSplitArgs(t *testing.T) {
	for in, want := range map[string][]string{
		"":                       nil,
		"  a=1   -j4 ":           {"a=1", "-j4"},
		`a="b c" 'd "e' f\ g ""`: {"a=b c", `d "e`, "f g", ""},
	} {
		if got, err := splitArgs(in); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	if _, err := splitArgs(`a="b`); err == nil {
		t.Error("want an error for an open quote")
	}
}

func TestDangerousTargetsAsk(t *testing.T) {
	m := open(t, 100, 24)
	press(m, "/", "w", "i", "p", "e", "enter")
	if !strings.Contains(screen(m), "! wipe") {
		t.Errorf("wipe should be marked:\n%s", screen(m))
	}
	for _, keys := range [][]string{{"enter", "enter"}, {"r", "n"}, {"t", "esc"}, {"a", "enter", "enter"}} {
		press(m, keys[:len(keys)-1]...)
		waitFor(t, m, "Run wipe? It deletes untracked files.")
		if cmd := press(m, keys[len(keys)-1]); cmd != nil || m.runner.Get("wipe") != nil {
			t.Fatalf("%v ran it", keys)
		}
	}
	press(m, "a")
	m.Update(tea.PasteMsg{Content: "name=data"})
	press(m, "enter", "y")
	waitFor(t, m, "wiped data")
	first := m.runner.Get("wipe")
	<-first.Done()
	m.Update(press(m, "r", "y")())
	if m.runner.Get("wipe") == first {
		t.Error("r then y should run it again")
	}

	press(m, "/", "esc", "/", "g", "o", "n", "e", "enter", "enter")
	waitFor(t, m, "Run all-gone? wipe deletes untracked files.")
}
