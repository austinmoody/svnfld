package tui

import (
	"fmt"
	"io"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/austinmoody/svnfld/internal/cli"
)

// Run opens the viewer on the dispatched input and returns the process exit
// status: 0 when the user quits, 2 when the controlling terminal cannot be
// opened for input. Keys are always read from the controlling terminal
// rather than stdin, because stdin may be the message itself.
func Run(in cli.ViewerInput) int {
	return run(in, openTTY, os.Stdout, os.Stderr)
}

// run is Run with its dependencies injected for tests.
func run(in cli.ViewerInput, open func() (*os.File, error), stdout, stderr io.Writer) int {
	tty, err := open()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: cannot open terminal for input: %v\n", err)
		return 2
	}
	defer func() { _ = tty.Close() }()
	m := newModel(in.Messages, in.Filename, in.HL7Version)
	p := tea.NewProgram(m, tea.WithInput(tty), tea.WithOutput(stdout), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return 2
	}
	return 0
}
