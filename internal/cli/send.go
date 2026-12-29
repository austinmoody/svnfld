package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
	"github.com/austinmoody/svnfld/hl7/spec"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// sendFlags holds the send subcommand's options.
type sendFlags struct {
	file       string
	strict     bool
	hl7Version string
	tls        tlsFlags
	timeout    time.Duration
}

// tlsFlags are shared by send and listen.
type tlsFlags struct {
	enabled  bool
	ca       string
	cert     string
	key      string
	insecure bool
}

func (f *tlsFlags) register(fs *flag.FlagSet, client bool) {
	fs.BoolVar(&f.enabled, "tls", false, "use TLS")
	fs.StringVar(&f.ca, "ca", "", "PEM `FILE` of trusted certificates")
	fs.StringVar(&f.cert, "cert", "", "PEM certificate `FILE`")
	fs.StringVar(&f.key, "key", "", "PEM private key `FILE`")
	if client {
		fs.BoolVar(&f.insecure, "insecure", false, "skip server certificate verification")
	}
}

// validate applies the rules common to both subcommands.
func (f *tlsFlags) validate() error {
	if !f.enabled {
		for name, set := range map[string]bool{"--ca": f.ca != "", "--cert": f.cert != "", "--key": f.key != "", "--insecure": f.insecure} {
			if set {
				return fmt.Errorf("%s requires --tls", name)
			}
		}
		return nil
	}
	if (f.cert == "") != (f.key == "") {
		return errors.New("--cert and --key must be given together")
	}
	return nil
}

func (f *tlsFlags) config() mllp.TLSConfig {
	return mllp.TLSConfig{Enabled: f.enabled, CAFile: f.ca, CertFile: f.cert, KeyFile: f.key, Insecure: f.insecure}
}

// parseAddr validates a host:port argument for send or listen.
func parseAddr(sub string, rest []string) (string, error) {
	if len(rest) == 0 {
		return "", fmt.Errorf("%s: address is required (HOST:PORT)", sub)
	}
	if len(rest) > 1 {
		return "", fmt.Errorf("%s: unexpected argument %q", sub, rest[1])
	}
	addr := rest[0]
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		return "", fmt.Errorf("%s: address %q must be HOST:PORT", sub, addr)
	}
	return addr, nil
}

// runSend delivers every message on input to one MLLP peer and prints each
// acknowledgement to stdout.
func runSend(args []string, stdin io.Reader, stdout, stderr io.Writer, opts Options) int {
	var fl sendFlags
	fs := flag.NewFlagSet("svnfld send", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	fs.StringVar(&fl.file, "f", "", "read input from `FILE` instead of stdin (- for stdin)")
	fs.BoolVar(&fl.strict, "strict", false, "exit 3 when any sent message has parse diagnostics")
	fs.StringVar(&fl.hl7Version, "hl7-version", "", "override the HL7 dictionary `VERSION` detected from MSH-12")
	fs.DurationVar(&fl.timeout, "timeout", mllp.DefaultTimeout, "bound each exchange")
	fl.tls.register(fs, true)

	if err := fs.Parse(interleave(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	addr, err := parseAddr("send", fs.Args())
	if err == nil {
		err = fl.tls.validate()
	}
	if err == nil && fl.hl7Version != "" && !shipped(fl.hl7Version) {
		err = fmt.Errorf("--hl7-version %q is not supported; supported: %s", fl.hl7Version, strings.Join(spec.Versions(), ", "))
	}
	if err == nil && fl.timeout <= 0 {
		err = errors.New("--timeout must be positive")
	}
	if err == nil {
		// Unreadable or mismatched TLS files are usage errors, caught before
		// input is read or a connection attempted, as for listen.
		err = fl.tls.config().Validate(false)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}

	loaded, err := load(fl.file, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}
	// An empty input is one item with nothing in it: report, do not send.
	var messages []*hl7.Message
	for _, m := range loaded {
		if len(m.Source) > 0 {
			messages = append(messages, m)
		}
	}
	for _, m := range loaded {
		_, _ = spec.DetectVersionWithOverride(m, fl.hl7Version)
	}
	reportDiagnostics(stderr, loaded)
	strictFailed := fl.strict && anyDiagnostics(loaded)
	if len(messages) == 0 {
		if strictFailed {
			return ExitStrict
		}
		return ExitNoMatch
	}

	ctx := opts.context()
	conn, err := mllp.Dial(ctx, mllp.Client{Addr: addr, TLS: fl.tls.config(), Timeout: fl.timeout})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %s\n", errText(err))
		if strictFailed {
			return ExitStrict
		}
		return ExitTransport
	}
	defer func() { _ = conn.Close() }()

	failed := false
	for i, m := range messages {
		prefix := ""
		if len(messages) > 1 {
			prefix = fmt.Sprintf("message %d: ", i+1)
		}
		ack, err := conn.Send(ctx, m.Serialize())
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "svnfld: %s%s\n", prefix, errText(err))
			failed = true
			break // the connection is gone; later messages cannot follow
		}
		if opts.StdoutIsTerminal {
			// Each segment takes one line, control characters escaped; the
			// trailing segment terminator is dropped, so the newline below
			// ends the acknowledgement without an empty line.
			_, _ = io.WriteString(stdout, termtext.Message(ack.Serialize()))
			_, _ = io.WriteString(stdout, "\n")
		} else {
			_, _ = stdout.Write(ack.Serialize())
			_, _ = io.WriteString(stdout, "\n")
		}
		r := mllp.Classify(ack)
		switch r.Class {
		case mllp.Accepted:
		case mllp.Malformed:
			_, _ = fmt.Fprintf(stderr, "svnfld: %sacknowledgement is malformed (MSA-1 %q)\n", prefix, r.Code)
			failed = true
		default:
			_, _ = fmt.Fprintf(stderr, "svnfld: %s%s %s", prefix, r.Class, r.Code)
			if r.Text != "" {
				// MSA-3 is peer text: always escaped, terminal or not, and it
				// stays on one line.
				_, _ = fmt.Fprintf(stderr, ": %s", termtext.Value([]byte(r.Text)))
			}
			_, _ = io.WriteString(stderr, "\n")
			failed = true
		}
	}
	switch {
	case strictFailed:
		return ExitStrict
	case failed:
		return ExitTransport
	}
	return ExitOK
}

// interleave lets flags follow the positional address, as the project brief's
// examples write them, by moving positionals after the flags.
func interleave(args []string, fs *flag.FlagSet) []string {
	var flags, positionals []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positionals = append(positionals, args[i+1:]...)
			i = len(args)
		case len(arg) > 1 && arg[0] == '-':
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")
			if !strings.Contains(name, "=") && i+1 < len(args) {
				if f := fs.Lookup(name); f != nil && !isBoolFlag(f) {
					i++
					flags = append(flags, args[i])
				}
			}
		default:
			positionals = append(positionals, arg)
		}
	}
	return append(flags, positionals...)
}

func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
