// Package cli implements svnfld's command-line mode: path queries and flat
// JSON output over one message or a batch, the send, listen, and diff
// subcommands, with the exit-code contract the shell relies on. Everything
// routes through [Run] so the whole surface is testable without a binary.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// Exit statuses, fixed by the CLI contract.
const (
	ExitOK      = 0 // success
	ExitNoMatch = 1 // the query matched nothing, send had nothing to send, or diff reported changes
	ExitUsage   = 2 // bad arguments, unreadable input, malformed path
	ExitStrict  = 3 // --strict and at least one queried message has diagnostics
	// ExitTransport is send or listen failing at the transport level —
	// connect, handshake, bind, timeout — or send receiving a missing,
	// malformed, errored, or rejected acknowledgement.
	ExitTransport = 4
)

// Options carries what only the process boundary knows.
type Options struct {
	// Version is the build's version string, shown by --version. Empty
	// means "dev".
	Version string
	// StdoutIsTerminal reports whether standard output is a terminal, which
	// decides between CLI and TUI mode when no path is given.
	StdoutIsTerminal bool
	// StdinIsTerminal reports whether standard input is a terminal — that is,
	// nothing was piped in. With no -f file that means there is no input to
	// view, so TUI mode prints usage instead of opening the viewer.
	StdinIsTerminal bool
	// OpenViewer opens the interactive viewer on the loaded input and returns
	// the process exit status. It is set by main to the TUI package's entry
	// point; nil means no viewer is built and TUI mode prints usage.
	OpenViewer func(ViewerInput) int
	// Context ends long-running subcommands: listen stops serving and send
	// abandons its exchange when it is done. Nil means Background.
	Context context.Context

	// listenReady, when set, is told the address listen bound before it
	// starts serving. Tests use it to bind ":0" without a port race.
	listenReady func(net.Addr)
	// listenWriteTimeout, when positive, overrides the 30 s WriteTimeout
	// that listen sets on its listener, so tests can use a short one.
	listenWriteTimeout time.Duration
}

// ViewerInput is what dispatch hands the interactive viewer: the parsed
// messages, where they came from, and the validated version override.
type ViewerInput struct {
	// Messages are the message items intake produced, in input order, with
	// batch envelopes already stripped. Empty input yields one empty message
	// so the viewer always has something to open.
	Messages []*hl7.Message
	// Filename is the -f argument, or empty when input came from stdin.
	Filename string
	// HL7Version is the --hl7-version override, already validated against the
	// shipped dictionaries, or empty for detection.
	HL7Version string
}

func (o Options) context() context.Context {
	if o.Context == nil {
		return context.Background()
	}
	return o.Context
}

// VersionString renders the --version line for a build version.
func VersionString(version string) string {
	if version == "" {
		version = "dev"
	}
	return "svnfld " + version + " — Sevenfold, an HL7v2 viewer, editor, and query tool"
}

// errFlag marks an error the flag package has already reported on stderr.
var errFlag = errors.New("flag error")

// flags holds every parsed command-line option.
type flags struct {
	file       string
	json       bool
	ndjson     bool
	raw        bool
	all        bool
	strict     bool
	hl7Version string
	version    bool
	path       string
	hasPath    bool
}

// Run executes the command line and returns the process exit status. It
// reads input only from stdin or the -f file, writes results to stdout and
// diagnostics and usage to stderr, and never panics on any input.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer, opts Options) int {
	if len(args) > 0 {
		switch args[0] {
		case "send":
			return runSend(args[1:], stdin, stdout, stderr, opts)
		case "listen":
			return runListen(args[1:], stdout, stderr, opts)
		case "diff":
			return runDiff(args[1:], stdin, stdout, stderr, opts)
		}
	}
	fl, err := parseArgs(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			// Solicited help (-h, --help) is not an error.
			return ExitOK
		}
		if !errors.Is(err, errFlag) {
			// The flag package has already printed its own errors and the
			// usage; only our own argument errors need reporting here.
			_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		}
		return ExitUsage
	}
	if fl.version {
		_, _ = fmt.Fprintln(stdout, VersionString(opts.Version))
		return ExitOK
	}

	var path hl7.Path
	if fl.hasPath {
		path, err = hl7.ParsePath(fl.path)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "svnfld: path %q: %v\n", fl.path, err)
			return ExitUsage
		}
	}
	if fl.hl7Version != "" && !shipped(fl.hl7Version) {
		_, _ = fmt.Fprintf(stderr, "svnfld: --hl7-version %q is not supported; supported: %s\n",
			fl.hl7Version, strings.Join(spec.Versions(), ", "))
		return ExitUsage
	}
	if fl.ndjson && !fl.json {
		_, _ = fmt.Fprintln(stderr, "svnfld: --ndjson requires --json")
		return ExitUsage
	}
	if !fl.hasPath && !fl.json {
		return runViewer(fl, stdin, stderr, opts)
	}

	messages, err := load(fl.file, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}
	queried := messages
	if !fl.json && !fl.all && len(queried) > 1 {
		queried = queried[:1]
	}
	for _, m := range queried {
		// The override was validated above, so this cannot fail.
		_, _ = spec.DetectVersionWithOverride(m, fl.hl7Version)
	}
	reportDiagnostics(stderr, queried)

	var matched int
	if fl.json {
		matched = writeJSON(stdout, queried, path, fl.hasPath, fl.raw, fl.ndjson, opts.StdoutIsTerminal)
	} else {
		matched = writeQuery(stdout, queried, path, fl.raw, opts.StdoutIsTerminal)
	}

	if fl.strict && anyDiagnostics(queried) {
		return ExitStrict
	}
	if matched == 0 && (fl.hasPath || len(queried) == 0) {
		// Only a query can fail to match; a whole-message dump of a message
		// with nothing in it is still a successful dump. Input holding no
		// messages at all — envelopes only — is the exception.
		return ExitNoMatch
	}
	return ExitOK
}

// runViewer is TUI mode: no path and no --json. It opens the viewer only when
// stdout is a terminal and there is input to show; a piped stdout, a bare
// invocation with nothing piped in, or a build without a viewer all print
// usage and exit 2, because there is nothing to do.
func runViewer(fl flags, stdin io.Reader, stderr io.Writer, opts Options) int {
	hasInput := fl.file != "" || !opts.StdinIsTerminal
	if !opts.StdoutIsTerminal || !hasInput || opts.OpenViewer == nil {
		usage(stderr)
		return ExitUsage
	}
	messages, err := load(fl.file, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}
	if len(messages) == 0 {
		messages = []*hl7.Message{hl7.Parse(nil)}
	}
	for _, m := range messages {
		// The override was validated above, so this cannot fail.
		_, _ = spec.DetectVersionWithOverride(m, fl.hl7Version)
	}
	filename := fl.file
	if filename == "-" {
		filename = ""
	}
	return opts.OpenViewer(ViewerInput{Messages: messages, Filename: filename, HL7Version: fl.hl7Version})
}

// parseArgs splits the positional path from the flags — the path may appear
// anywhere, per the project brief's examples — and parses the rest with the
// standard flag package.
func parseArgs(args []string, stderr io.Writer) (flags, error) {
	var fl flags
	fs := flag.NewFlagSet("svnfld", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	fs.StringVar(&fl.file, "f", "", "read input from `FILE` instead of stdin (- for stdin)")
	fs.BoolVar(&fl.json, "json", false, "emit the message as flat JSON")
	fs.BoolVar(&fl.ndjson, "ndjson", false, "with --json, one object per line for batches")
	fs.BoolVar(&fl.raw, "raw", false, "print values undecoded, as they appear in the source")
	fs.BoolVar(&fl.all, "all", false, "query every message on input, not only the first")
	fs.BoolVar(&fl.strict, "strict", false, "exit 3 when any queried message has parse diagnostics")
	fs.StringVar(&fl.hl7Version, "hl7-version", "", "override the HL7 dictionary `VERSION` detected from MSH-12")
	fs.BoolVar(&fl.version, "version", false, "print the program version and exit")

	flagArgs := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			flagArgs = append(flagArgs, args[i:]...)
			i = len(args)
		case len(arg) > 1 && arg[0] == '-':
			flagArgs = append(flagArgs, arg)
			if takesValue(arg) && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		case fl.hasPath:
			return fl, fmt.Errorf("unexpected argument %q: only one path may be given", arg)
		default:
			fl.path, fl.hasPath = arg, true
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return fl, err
		}
		return fl, fmt.Errorf("%w: %w", errFlag, err)
	}
	rest := fs.Args()
	if len(rest) > 0 {
		if fl.hasPath {
			return fl, fmt.Errorf("unexpected argument %q: only one path may be given", rest[0])
		}
		if len(rest) > 1 {
			return fl, fmt.Errorf("unexpected argument %q: only one path may be given", rest[1])
		}
		fl.path, fl.hasPath = rest[0], true
	}
	return fl, nil
}

// takesValue reports whether a flag argument consumes the next argument as
// its value: the value-taking flags, written without an inline "=value".
func takesValue(arg string) bool {
	name := strings.TrimLeft(arg, "-")
	if strings.Contains(name, "=") {
		return false
	}
	return name == "f" || name == "hl7-version"
}

// shipped reports whether the version names an embedded dictionary.
func shipped(version string) bool {
	for _, v := range spec.Versions() {
		if v == version {
			return true
		}
	}
	return false
}

// load reads the whole input, runs intake, and keeps the messages: batch
// and file envelope segments are never queried.
func load(file string, stdin io.Reader) ([]*hl7.Message, error) {
	var (
		src []byte
		err error
	)
	if file == "" || file == "-" {
		src, err = io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("reading stdin: %w", err)
		}
	} else {
		src, err = os.ReadFile(file)
		if err != nil {
			return nil, err
		}
	}
	var messages []*hl7.Message
	for _, item := range hl7.Ingest(src) {
		if item.Kind == hl7.ItemMessage {
			messages = append(messages, item.Message)
		}
	}
	return messages, nil
}

// errText renders an error for stderr. stderr is for people, and a transport
// error can hold text the peer selected — a certificate's DNS names — so it is
// always escaped, terminal or not.
func errText(err error) string {
	return termtext.Value([]byte(err.Error()))
}

// reportDiagnostics writes every queried message's diagnostics to stderr,
// one per line, prefixed with the message index when more than one message
// was queried.
func reportDiagnostics(w io.Writer, messages []*hl7.Message) {
	for i, m := range messages {
		for _, d := range m.Diagnostics {
			if len(messages) > 1 {
				_, _ = fmt.Fprintf(w, "message %d: %s\n", i+1, d)
			} else {
				_, _ = fmt.Fprintf(w, "%s\n", d)
			}
		}
	}
}

// anyDiagnostics reports whether any message carries a diagnostic.
func anyDiagnostics(messages []*hl7.Message) bool {
	for _, m := range messages {
		if len(m.Diagnostics) > 0 {
			return true
		}
	}
	return false
}

// usage prints the command-line summary.
func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `usage: svnfld -f FILE                 (interactive viewer, in a terminal)
       svnfld [PATH] [flags] [-f FILE]
       svnfld --json [PATH] [flags] [-f FILE]
       svnfld send HOST:PORT [--tls ...] [--timeout D] [-f FILE]
       svnfld listen [HOST]:PORT [--out DIR] [--max-connections N] [--max-frame-size B]
                                [--read-timeout D] [--tls --cert F --key F [--ca F]]
       svnfld diff OLD NEW [--at PATH] [--json]
       svnfld --version

View an HL7v2 message interactively, query one element of it, or dump it as
flat JSON. Input is read from FILE or stdin; MLLP framing and batch envelopes
are handled. With input and a terminal, and no PATH or --json, the viewer opens.

  PATH            e.g. PID-5.1, OBX[*]-3.1, PID-3(2).1, PID  (one value per line)

  -f FILE         read from FILE instead of stdin (- for stdin)
  --json          emit flat JSON: {"PID.5.1":"SMITH", ...}; batches as an array
  --ndjson        with --json, one object per line for batches
  --raw           print values undecoded, as they appear in the source
  --all           query every message on input, not only the first
  --strict        exit 3 when any queried message has parse diagnostics
  --hl7-version V override the dictionary version detected from MSH-12
  --version       print the program version

send  delivers every message on input over MLLP and prints each ACK to stdout
  --tls           connect with TLS; --ca FILE trusts that bundle instead of the
                  system roots; --cert/--key FILE present a client certificate;
                  --insecure skips server verification
  --timeout D     bound each exchange (default 30s)

listen  accepts MLLP connections, writes every message out, and acknowledges it
        AA once stored (AE if it could not be stored)
  --out DIR           one file per message, <utc-time>_<MSH-10>.hl7 (default stdout)
  --max-connections N refuse connections beyond N (default 16)
  --max-frame-size B  close a connection whose frame exceeds B bytes (default 8388608)
  --read-timeout D    close a connection that takes longer than D to send one
                      frame; 0 means no limit (default 0)
  --tls               serve TLS with --cert/--key FILE; --ca FILE requires and
                      verifies client certificates

diff  compares two messages (or two batches, paired by index) and prints every
      difference as a path-addressed change
  OLD NEW         the two inputs; either may be - for stdin, but not both
  --at PATH       diff only the subtrees PATH resolves to in both inputs
  --json          one change object per line:
                  {"path":"PID-5.1","kind":"changed","old":"EVE","new":"ADAM","message":1}
  human output    ~ PATH: OLD -> NEW   + PATH: NEW   - PATH: OLD   ~ PATH: moved
                  lines begin with "message N: " when either input holds
                  multiple messages; an unpaired message prints as
                  "message N: + (message)" / "message N: - (message)"

exit status: 0 success, 1 no match or nothing to send (diff: differences found),
             2 usage error, 3 diagnostics with --strict, 4 transport or
             acknowledgement failure
`)
}
