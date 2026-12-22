package ui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// foreground runs a target with the real terminal, for targets that ask
// questions or open something interactive. It waits for enter afterwards, so
// the output can be read before the interface comes back.
type foreground struct{ cmd *exec.Cmd }

func (f *foreground) SetStdin(io.Reader)  {}
func (f *foreground) SetStdout(io.Writer) {}
func (f *foreground) SetStderr(io.Writer) {}

func (f *foreground) Run() error {
	// The real files, not what Bubble Tea offers: a program only sees a
	// terminal if it is handed one directly.
	f.cmd.Stdin, f.cmd.Stdout, f.cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	fmt.Printf("\x1b[2m$ %s\x1b[m\n", strings.Join(f.cmd.Args, " "))
	err := f.cmd.Run()
	result := "finished"
	if err != nil {
		result = err.Error()
	}
	fmt.Printf("\n\x1b[2m%s. Press enter to go back to lazymake.\x1b[m", result)
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	return err
}
