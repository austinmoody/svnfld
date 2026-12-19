// Command svnfld is Sevenfold: an HL7v2 viewer, editor, and query tool for
// the terminal. Given a path or piped output it runs as a query tool; send
// and listen move messages over MLLP; given a file (or piped input) in a
// terminal it opens the interactive viewer.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/austinmoody/svnfld/internal/cli"
	"github.com/austinmoody/svnfld/internal/tui"
)

// version is set at build time: go build -ldflags "-X main.version=1.2.3".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, cli.Options{
		Version:          version,
		StdoutIsTerminal: isTerminal(os.Stdout),
		StdinIsTerminal:  isTerminal(os.Stdin),
		OpenViewer:       tui.Run,
		Context:          ctx,
	})
	stop()
	os.Exit(code)
}

// isTerminal reports whether the file is a character device — a terminal
// rather than a pipe or a regular file.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
