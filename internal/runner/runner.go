//go:build unix

// Package runner runs make targets in the background and keeps their output.
package runner

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/jflorberg/lazymake/internal/vt"
)

// State says how a run is doing.
type State int

const (
	Running State = iota
	Stopping
	OK
	Failed
	Stopped // ended because the user asked for it
)

// How long a process group gets to act on each signal. SIGINT gets the
// longest: "docker compose up" needs up to ten seconds to stop its containers.
const (
	interruptGrace = 12 * time.Second
	orphanGrace    = 2 * time.Second // after make itself is gone
	terminateGrace = 3 * time.Second
)

// Runner starts targets of one Makefile. A target has at most one run at a time.
type Runner struct {
	Make string   // make program
	Args []string // arguments before the target, such as -f file
	Dir  string

	mu         sync.Mutex
	runs       map[string]*Run
	cols, rows int
	changed    chan struct{}
}

// New returns a runner for the directory dir.
func New(makeProgram, dir string, args ...string) *Runner {
	return &Runner{
		Make: makeProgram, Args: args, Dir: dir,
		runs: map[string]*Run{}, cols: 80, rows: 24,
		changed: make(chan struct{}, 1),
	}
}

// Changed receives a value after output has arrived or a state has changed.
func (r *Runner) Changed() <-chan struct{} { return r.changed }

func (r *Runner) notify() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// Command returns the make command for a target, not yet connected to anything.
func (r *Runner) Command(target string, args []string) *exec.Cmd {
	argv := append(append([]string{}, r.Args...), target)
	cmd := exec.Command(r.Make, append(argv, args...)...)
	cmd.Dir = r.Dir
	cmd.Env = environ()
	return cmd
}

// environ drops what an outer make passes to its children, so that lazymake
// itself can be started from a Makefile.
func environ() []string {
	var env []string
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "MAKEFLAGS", "MFLAGS", "MAKELEVEL", "MAKEOVERRIDES":
		default:
			env = append(env, kv)
		}
	}
	return env
}

// Run is one execution of a target.
type Run struct {
	Target string
	Args   []string
	Log    *vt.Buffer

	mu         sync.Mutex
	state      State
	code       int
	start, end time.Time
	group      int
	exited     chan struct{} // make itself has exited
	done       chan struct{} // everything is over and state is final
	kill       chan struct{} // closed to skip the polite signals
	term       *os.File
}

// ErrRunning means the target is already running.
var ErrRunning = errors.New("already running")

// Start runs a target in the background.
func (r *Runner) Start(target string, args []string) (*Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.runs[target]; old != nil && old.Active() {
		return old, ErrRunning
	}

	term, tty, err := pty.Open()
	if err != nil {
		return nil, err
	}
	_ = pty.Setsize(term, &pty.Winsize{Rows: uint16(r.rows), Cols: uint16(r.cols)})

	cmd := r.Command(target, args)
	// Output goes to a pseudo-terminal, so tools use colour and don't hold
	// lines back. Input is /dev/null, so a prompt fails instead of waiting
	// forever for an answer nobody can type.
	cmd.Stdout, cmd.Stderr = tty, tty
	// A new session gives the run its own process group to signal. The
	// pseudo-terminal is deliberately not its controlling terminal: if it
	// were, servers a recipe leaves in the background would be hung up on
	// when make exits.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	start := time.Now()
	err = cmd.Start()
	_ = tty.Close()
	if err != nil {
		_ = term.Close()
		return nil, err
	}

	run := &Run{
		Target: target, Args: args, Log: vt.New(),
		start: start, group: cmd.Process.Pid, term: term,
		exited: make(chan struct{}), done: make(chan struct{}), kill: make(chan struct{}),
	}
	run.Log.SetHeight(r.rows)
	r.runs[target] = run

	drained := make(chan struct{})
	go func() {
		defer close(drained)
		buf := make([]byte, 32*1024)
		for {
			n, err := term.Read(buf)
			if n > 0 {
				_, _ = run.Log.Write(buf[:n])
				r.notify()
			}
			if err != nil {
				break
			}
		}
		run.mu.Lock()
		run.term = nil
		run.mu.Unlock()
		_ = term.Close()
	}()
	go func() {
		err := cmd.Wait()
		close(run.exited)
		// Let the last output in. Something left in the background can keep
		// the terminal open, so don't insist; it may go on writing to the log.
		select {
		case <-drained:
		case <-time.After(300 * time.Millisecond):
		}
		run.finish(err)
		r.notify()
	}()
	r.notify()
	return run, nil
}

func (run *Run) finish(err error) {
	run.mu.Lock()
	stopping := run.state == Stopping
	run.mu.Unlock()
	if stopping {
		for run.groupAlive() { // terminate is working on it
			time.Sleep(20 * time.Millisecond)
		}
	}

	run.mu.Lock()
	defer run.mu.Unlock()
	run.end = time.Now()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		run.code = exit.ExitCode()
	default:
		run.code = -1
	}
	switch {
	case stopping:
		run.state = Stopped
	case err == nil:
		run.state = OK
	default:
		run.state = Failed
	}
	close(run.done)
}

// Stop ends the run and everything it started: first politely, then by force.
// Calling it again while it is stopping kills it at once.
func (run *Run) Stop() {
	run.mu.Lock()
	defer run.mu.Unlock()
	switch run.state {
	case Running:
		run.state = Stopping
		go run.terminate()
	case Stopping:
		select {
		case <-run.kill:
		default:
			close(run.kill)
		}
	}
}

func (run *Run) terminate() {
	_ = syscall.Kill(-run.group, syscall.SIGINT)
	// Shells start "command &" with SIGINT ignored, so once make has gone
	// there is little point in waiting the full time for what is left.
	if run.gone(interruptGrace, run.exited) {
		return
	}
	_ = syscall.Kill(-run.group, syscall.SIGTERM)
	if run.gone(terminateGrace, nil) {
		return
	}
	_ = syscall.Kill(-run.group, syscall.SIGKILL)
}

// gone waits for the process group to end. It gives up after limit, soon
// after hurry is closed, or at once when a kill is asked for.
func (run *Run) gone(limit time.Duration, hurry <-chan struct{}) bool {
	deadline := time.After(limit)
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for run.groupAlive() {
		select {
		case <-poll.C:
		case <-hurry:
			hurry = nil
			deadline = time.After(orphanGrace)
		case <-deadline:
			return false
		case <-run.kill:
			_ = syscall.Kill(-run.group, syscall.SIGKILL)
			return false
		}
	}
	return true
}

func (run *Run) groupAlive() bool { return syscall.Kill(-run.group, 0) == nil }

// Done is closed when the run is over.
func (run *Run) Done() <-chan struct{} { return run.done }

// Status returns the state and, for a finished run, the exit code.
func (run *Run) Status() (State, int) {
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.state, run.code
}

// Active reports whether the run has not ended yet.
func (run *Run) Active() bool {
	s, _ := run.Status()
	return s == Running || s == Stopping
}

// Elapsed returns how long the run took, or has taken so far.
func (run *Run) Elapsed() time.Duration {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.end.IsZero() {
		return time.Since(run.start)
	}
	return run.end.Sub(run.start)
}

// Get returns the latest run of a target, or nil.
func (r *Runner) Get(target string) *Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runs[target]
}

// Active returns the runs that have not ended.
func (r *Runner) Active() []*Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*Run
	for _, run := range r.runs {
		if run.Active() {
			out = append(out, run)
		}
	}
	return out
}

// Resize tells the programs how much room their output has.
func (r *Runner) Resize(cols, rows int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cols, r.rows = max(cols, 1), max(rows, 1)
	for _, run := range r.runs {
		run.Log.SetHeight(r.rows)
		run.mu.Lock()
		if run.term != nil {
			_ = pty.Setsize(run.term, &pty.Winsize{Rows: uint16(r.rows), Cols: uint16(r.cols)})
		}
		run.mu.Unlock()
	}
}

// StopAll stops every active run and waits until they are gone.
func (r *Runner) StopAll() {
	runs := r.Active()
	for _, run := range runs {
		if s, _ := run.Status(); s == Running {
			run.Stop()
		}
	}
	for _, run := range runs {
		<-run.Done()
	}
}
