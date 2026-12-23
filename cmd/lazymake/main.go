// Command lazymake is a terminal UI for Makefiles.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"

	tea "charm.land/bubbletea/v2"

	"github.com/jflorberg/lazymake/internal/config"
	"github.com/jflorberg/lazymake/internal/makefile"
	"github.com/jflorberg/lazymake/internal/runner"
	"github.com/jflorberg/lazymake/internal/ui"
)

// version is set when building with make.
var version = ""

// versionName falls back on what "go install ...@v1.2.3" records.
func versionName() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "lazymake:", err)
		os.Exit(1)
	}
}

func run() error {
	dir := flag.String("C", ".", "run in `directory`")
	name := flag.String("f", "", "use `file` as the Makefile")
	program := flag.String("make", "make", "make `program` to use")
	list := flag.Bool("list", false, "print the targets and exit")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("lazymake", versionName())
		return nil
	}
	if flag.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (see lazymake -h)", flag.Arg(0))
	}

	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	var args []string // only what the user chose; make finds the rest itself
	if *name != "" {
		args = []string{"-f", *name}
	} else if *name, err = makefile.Find(abs); err != nil {
		return err
	}
	path := *name
	if !filepath.IsAbs(path) {
		path = filepath.Join(abs, path)
	}
	file, err := makefile.Parse(abs, path)
	if err != nil {
		return err
	}
	if len(file.Targets) == 0 {
		return fmt.Errorf("no targets in %s", path)
	}
	if *list {
		for _, t := range file.Targets {
			if !t.Hidden() {
				fmt.Printf("%-24s %s\n", t.Name, t.Summary())
			}
		}
		return nil
	}
	if _, err := exec.LookPath(*program); err != nil {
		return err
	}

	r := runner.New(*program, abs, args...)
	defer r.StopAll() // however the interface ends, leave nothing running
	settings, err := config.Path()
	if err != nil {
		return err
	}
	conf, err := config.Load(settings)
	if err != nil {
		return err
	}
	saveTheme := func(name string) error {
		conf.Theme = name
		return config.Save(settings, conf)
	}
	p := tea.NewProgram(ui.New(file, r, conf.Theme, saveTheme))
	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP) // the terminal window was closed
	go func() {
		<-hangup
		p.Quit()
	}()
	if _, err := p.Run(); err != nil && !errors.Is(err, tea.ErrInterrupted) {
		return err
	}
	return nil
}
