//go:build unix

package runner

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func newRunner(t *testing.T, makefile string) *Runner {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte(makefile), 0o600); err != nil {
		t.Fatal(err)
	}
	r := New("make", dir)
	t.Cleanup(func() {
		for _, run := range r.Active() {
			_ = syscall.Kill(-run.group, syscall.SIGKILL)
		}
	})
	return r
}

func start(t *testing.T, r *Runner, target string, args ...string) *Run {
	t.Helper()
	run, err := r.Start(target, args)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func wait(t *testing.T, run *Run, limit time.Duration) {
	t.Helper()
	select {
	case <-run.Done():
	case <-time.After(limit):
		t.Fatalf("%s did not end; output:\n%s", run.Target, run.Log.Tail(50))
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 250 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// pid reads the process id a recipe has written to a file.
func pid(t *testing.T, r *Runner, name string) int {
	t.Helper()
	var n int
	eventually(t, name, func() bool {
		data, _ := os.ReadFile(filepath.Join(r.Dir, name))
		n, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return n > 0
	})
	return n
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func TestResults(t *testing.T) {
	t.Setenv("MAKEFLAGS", "n") // as if started from an outer "make -n"
	r := newRunner(t, `
ok:
	@echo "hello $(name)"
	@test -t 1 && echo on a terminal
bad:
	@echo oops >&2; exit 3
ask:
	@read answer && echo "got $$answer"
`)
	run := start(t, r, "ok", "name=big world")
	wait(t, run, 10*time.Second)
	if s, code := run.Status(); s != OK || code != 0 {
		t.Errorf("state %v, code %d", s, code)
	}
	if got := run.Log.Tail(9); got != "hello big world\non a terminal" {
		t.Errorf("output %q", got)
	}

	for _, target := range []string{"bad", "ask"} { // ask must fail, not hang
		run := start(t, r, target)
		wait(t, run, 10*time.Second)
		if s, code := run.Status(); s != Failed || code != 2 {
			t.Errorf("%s: state %v, code %d", target, s, code)
		}
	}
	if got := r.Get("bad").Log.Tail(9); !strings.Contains(got, "oops") {
		t.Errorf("stderr is missing: %q", got)
	}
}

func TestAllOutputArrives(t *testing.T) {
	r := newRunner(t, "many:\n\t@seq 1 5000\n")
	for range 5 {
		run := start(t, r, "many")
		wait(t, run, 10*time.Second)
		if n, last := run.Log.Rows(80), run.Log.Tail(1); n != 5000 || last != "5000" {
			t.Fatalf("got %d rows, the last is %q", n, last)
		}
	}
}

func TestParallelRunsAndRefusedDuplicate(t *testing.T) {
	r := newRunner(t, "a b:\n\t@echo up; sleep 60\n")
	a, b := start(t, r, "a"), start(t, r, "b")
	eventually(t, "both to run", func() bool {
		return a.Log.Tail(1) == "up" && b.Log.Tail(1) == "up"
	})
	if _, err := r.Start("a", nil); err != ErrRunning {
		t.Errorf("a second start gave %v", err)
	}
	if n := len(r.Active()); n != 2 {
		t.Errorf("%d active", n)
	}
	r.StopAll()
	if n := len(r.Active()); n != 0 {
		t.Errorf("%d active after StopAll", n)
	}
}

func TestStopEndsTheWholeTree(t *testing.T) {
	// The first child ignores SIGINT, as anything a shell starts with & does.
	r := newRunner(t, `
tree:
	@sleep 300 & echo $$! > background; sh -c 'echo $$$$ > nested; exec sleep 300'
`)
	run := start(t, r, "tree")
	background, nested := pid(t, r, "background"), pid(t, r, "nested")
	run.Stop()
	wait(t, run, 10*time.Second)
	if s, _ := run.Status(); s != Stopped {
		t.Errorf("state %v", s)
	}
	// A killed orphan stays visible for a moment, until the system reaps it.
	eventually(t, "every process to go", func() bool { return !alive(background) && !alive(nested) })
}

func TestStopTwiceKills(t *testing.T) {
	r := newRunner(t, `
stubborn:
	@trap '' INT TERM; echo $$$$ > pid; while :; do sleep 1; done
`)
	run := start(t, r, "stubborn")
	p := pid(t, r, "pid")
	run.Stop()
	time.Sleep(200 * time.Millisecond)
	if !run.Active() {
		t.Fatal("expected it to resist the first stop")
	}
	run.Stop()
	wait(t, run, 3*time.Second)
	eventually(t, "it to go", func() bool { return !alive(p) })
}

func TestBackgroundServerOutlivesItsTarget(t *testing.T) {
	r := newRunner(t, "serve:\n\t@nohup sleep 300 >/dev/null 2>&1 & echo $$! > pid\n"+
		"noisy:\n\t@(while :; do echo tick; sleep 0.1; done) & echo $$! > noisypid\n")
	for target, file := range map[string]string{"serve": "pid", "noisy": "noisypid"} {
		run := start(t, r, target)
		wait(t, run, 5*time.Second)
		p := pid(t, r, file)
		time.Sleep(300 * time.Millisecond)
		if s, _ := run.Status(); s != OK || !alive(p) {
			t.Errorf("%s: state %v, server alive %v", target, s, alive(p))
		}
		run.Stop() // the run is over, so this must not touch the server
		time.Sleep(50 * time.Millisecond)
		if !alive(p) {
			t.Errorf("%s: Stop on a finished run killed the server", target)
		}
		_ = syscall.Kill(-run.group, syscall.SIGKILL)
	}
}
