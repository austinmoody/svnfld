package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// maxDiagnosticsPerMessage caps how many parse diagnostics of one message are
// printed to stderr; the rest are summarized in a single count line.
const maxDiagnosticsPerMessage = 20

// listenFlags holds the listen subcommand's options.
type listenFlags struct {
	out            string
	maxConnections int
	maxFrameSize   int
	readTimeout    time.Duration
	tls            tlsFlags
}

// runListen accepts MLLP connections, acknowledges every message AA, and
// writes each one out — to its own file under --out, or to stdout.
func runListen(args []string, stdout, stderr io.Writer, opts Options) int {
	var fl listenFlags
	fs := flag.NewFlagSet("svnfld listen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	fs.StringVar(&fl.out, "out", "", "write one file per message into `DIR`")
	fs.IntVar(&fl.maxConnections, "max-connections", 16, "refuse connections beyond `N` (>= 1)")
	fs.IntVar(&fl.maxFrameSize, "max-frame-size", 8388608, "close a connection whose frame exceeds `BYTES` (>= 1)")
	fs.DurationVar(&fl.readTimeout, "read-timeout", 0, "close a connection that takes longer than `D` to send one frame (0 = no limit)")
	fl.tls.register(fs, false)

	if err := fs.Parse(interleave(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	addr, err := parseAddr("listen", fs.Args())
	if err == nil {
		err = fl.tls.validate()
	}
	if err == nil && fl.tls.enabled && fl.tls.cert == "" {
		err = errors.New("--tls requires --cert and --key")
	}
	if err == nil && fl.maxConnections < 1 {
		err = fmt.Errorf("--max-connections must be at least 1, got %d", fl.maxConnections)
	}
	if err == nil && fl.maxFrameSize < 1 {
		err = fmt.Errorf("--max-frame-size must be at least 1, got %d", fl.maxFrameSize)
	}
	if err == nil && fl.readTimeout < 0 {
		err = fmt.Errorf("--read-timeout must not be negative, got %s", fl.readTimeout)
	}
	if err == nil && fl.out != "" {
		err = prepareOutDir(fl.out)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}

	// Two locks (D8): stdout carries only messages, stderr carries
	// diagnostics, errors, and the listener's ErrorLog. A stdout pipe
	// that nobody reads must not stop a stderr line, because a blocked
	// ErrorLog would stop the accept loop.
	var outMu sync.Mutex // serializes stdout message writes
	var errMu sync.Mutex // serializes stderr writes
	// sink stores the message and reports whether it landed. The
	// acknowledgement depends on the answer: a peer must never get AA for
	// a message that was not durably written.
	sink := func(m *hl7.Message) error {
		errMu.Lock()
		// A hostile frame can carry millions of diagnostics; print the first
		// few and a count of the rest so one frame cannot flood stderr (and
		// hold errMu — and with MaxActive the only processing slot) for long.
		for i, d := range m.Diagnostics {
			if i >= maxDiagnosticsPerMessage {
				_, _ = fmt.Fprintf(stderr, "... and %d more diagnostic(s)\n", len(m.Diagnostics)-maxDiagnosticsPerMessage)
				break
			}
			_, _ = fmt.Fprintf(stderr, "%s\n", d)
		}
		errMu.Unlock()
		outMu.Lock()
		defer outMu.Unlock()
		if fl.out == "" {
			// On a terminal each segment takes one line with control
			// characters escaped; a pipe gets the bytes exactly as
			// received. --out files always hold the exact bytes.
			if opts.StdoutIsTerminal {
				if _, err := io.WriteString(stdout, termtext.Message(m.Source)); err != nil {
					return err
				}
			} else if _, err := stdout.Write(m.Source); err != nil {
				return err
			}
			_, err := io.WriteString(stdout, "\n")
			return err
		}
		return writeMessageFile(fl.out, m)
	}
	handler := func(m *hl7.Message) *hl7.Message {
		if err := sink(m); err != nil {
			errMu.Lock()
			_, _ = fmt.Fprintf(stderr, "svnfld: %s\n", errText(err))
			errMu.Unlock()
			return hl7.Parse(mllp.BuildACK(m, mllp.AE, "svnfld could not store the message"))
		}
		return hl7.Parse(mllp.BuildACK(m, mllp.AA, ""))
	}

	ctx := opts.context()
	l, err := mllp.Listen(ctx, addr, fl.tls.config(), handler)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		if errors.Is(err, mllp.ErrTLSConfig) {
			return ExitUsage
		}
		return ExitTransport
	}
	l.ErrorLog = lockedWriter{w: stderr, mu: &errMu}
	l.MaxConns = fl.maxConnections
	l.MaxFrameSize = fl.maxFrameSize
	l.ReadTimeout = fl.readTimeout
	l.MaxActive = 1 // messages are parsed and written one at a time
	l.WriteTimeout = 30 * time.Second
	if opts.listenWriteTimeout > 0 {
		l.WriteTimeout = opts.listenWriteTimeout // tests use a short timeout
	}
	if opts.listenReady != nil {
		opts.listenReady(l.Addr())
	}
	if err := l.Serve(); err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitTransport
	}
	return ExitOK
}

// lockedWriter serializes the listener's error lines with message output.
// The lines can hold text a peer caused, so they are always escaped, terminal
// or not: each line ends with its own line feed, which is kept.
type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	esc := termtext.Message(p)
	if len(p) > 0 && p[len(p)-1] == '\n' {
		esc += "\n"
	}
	_, err := l.w.Write([]byte(esc))
	return len(p), err
}

// prepareOutDir creates the directory and proves it is writable before the
// port is bound, so a bad --out is a usage error rather than lost messages.
func prepareOutDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("--out %s: %w", dir, err)
	}
	probe, err := os.CreateTemp(dir, ".svnfld-probe-*")
	if err != nil {
		return fmt.Errorf("--out %s is not writable: %w", dir, err)
	}
	_ = probe.Close()
	return os.Remove(probe.Name())
}

// writeMessageFile stores one message as <utc-time>_<MSH-10>.hl7, writing to
// a temporary file first and linking it into place so a reader never sees a
// partial file and an existing file is never overwritten.
func writeMessageFile(dir string, m *hl7.Message) error {
	tmp, err := os.CreateTemp(dir, ".svnfld-*.tmp")
	if err != nil {
		return fmt.Errorf("writing message: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(m.Source); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing message: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing message: %w", err)
	}

	base := mllp.Clock().UTC().Format("20060102T150405.000000Z")
	if id := sanitizeID(controlID(m)); id != "" {
		base += "_" + id
	}
	for n := 0; ; n++ {
		name := base
		if n > 0 {
			name += fmt.Sprintf("-%d", n)
		}
		target := filepath.Join(dir, name+".hl7")
		err := os.Link(tmp.Name(), target)
		if err == nil {
			return nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		// Filesystems without hard links (some network mounts, FAT): fall
		// back to an exclusive create plus copy, which still never
		// overwrites an existing file.
		copyErr := placeExclusive(tmp.Name(), target)
		if copyErr == nil {
			return nil
		}
		if errors.Is(copyErr, os.ErrExist) {
			continue
		}
		return fmt.Errorf("writing message: %w", err)
	}
}

// placeExclusive copies src into a freshly, exclusively created target,
// for filesystems where os.Link is unavailable.
func placeExclusive(src, target string) error {
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err == nil {
		_, err = f.Write(data)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(target)
	}
	return err
}

// controlID returns MSH-10, or "" when the message has none.
func controlID(m *hl7.Message) string {
	p, _ := hl7.ParsePath("MSH-10")
	matches := m.Resolve(p)
	if len(matches) == 0 {
		return ""
	}
	return m.Value(matches[0].Span)
}

// sanitizeID keeps a control ID to a file-name-safe subset, capped so a
// pathological MSH-10 cannot produce an unwieldy name.
func sanitizeID(id string) string {
	const maxLen = 64
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= maxLen {
			break
		}
	}
	return strings.Trim(b.String(), "._")
}
