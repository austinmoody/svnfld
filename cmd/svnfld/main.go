// Command svnfld is Sevenfold: an HL7v2 viewer, editor, and query tool for
// the terminal. Given a path or piped output it runs as a query tool; send
// and listen move messages over MLLP; given a file (or piped input) in a
// terminal it opens the interactive viewer.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/austinmoody/svnfld/internal/cli"
	"github.com/austinmoody/svnfld/internal/tui"
)

// version is set at build time: go build -ldflags "-X main.version=1.2.3".
// When unset, main resolves the version from the Go build info instead:
// the VCS stamp of a local build, the module version of a
// `go install pkg@version` binary, or "dev" when neither is available.
var version = "dev"

func main() {
	bi, _ := debug.ReadBuildInfo()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, cli.Options{
		Version:          resolveVersion(bi, version),
		StdoutIsTerminal: isTerminal(os.Stdout),
		StdinIsTerminal:  isTerminal(os.Stdin),
		OpenViewer:       tui.Run,
		Context:          ctx,
	})
	stop()
	os.Exit(code)
}

// resolveVersion picks the version string shown by --version. The ldflags
// value (set by release builds) wins verbatim when present; otherwise the
// build info supplies a VCS stamp (local go build in the checkout) or a
// module version (go install ...@vX.Y.Z, trimmed of the leading "v" so it
// matches the release binary's injected version), falling back to "dev".
func resolveVersion(info *debug.BuildInfo, injected string) string {
	if injected != "" && injected != "dev" {
		return injected
	}
	if info != nil {
		var rev, modified string
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
		if rev != "" { // built inside a VCS checkout
			v := "dev-" + rev[:min(12, len(rev))]
			if modified == "true" {
				v += "-dirty"
			}
			return v
		}
		if v := info.Main.Version; v != "" && v != "(devel)" { // go install pkg@version
			return strings.TrimPrefix(v, "v")
		}
	}
	return "dev"
}

// isTerminal reports whether the file is a character device — a terminal
// rather than a pipe or a regular file.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
