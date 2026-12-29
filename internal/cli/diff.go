package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// diffFlags holds the diff subcommand's options. file is registered only so
// that -f can be rejected with a message of its own.
type diffFlags struct {
	at   string
	json bool
	file string
}

// runDiff implements the diff subcommand: `svnfld diff OLD NEW [--at PATH]
// [--json]`. OLD and NEW are file paths, and either may be - for stdin, but
// not both. Exit status is diff(1)-style and local to the subcommand: 0 no
// reported differences, 1 at least one change, 2 usage or input error.
func runDiff(args []string, stdin io.Reader, stdout, stderr io.Writer, opts Options) int {
	var fl diffFlags
	fs := flag.NewFlagSet("svnfld diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { usage(stderr) }
	fs.StringVar(&fl.at, "at", "", "diff only the subtrees `PATH` resolves to in both inputs")
	fs.BoolVar(&fl.json, "json", false, "emit one change object per line (NDJSON)")
	fs.StringVar(&fl.file, "f", "", "not valid for diff")
	if err := fs.Parse(interleave(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if fl.file != "" {
		_, _ = fmt.Fprintln(stderr, "svnfld: -f is not valid for diff: the two inputs are the positional operands OLD NEW")
		return ExitUsage
	}
	operands := fs.Args()
	if len(operands) != 2 {
		_, _ = fmt.Fprintf(stderr, "svnfld: diff requires two operands OLD NEW, got %d\n", len(operands))
		return ExitUsage
	}
	oldOp, newOp := operands[0], operands[1]
	if oldOp == "" || newOp == "" {
		_, _ = fmt.Fprintln(stderr, "svnfld: diff operands must not be empty")
		return ExitUsage
	}
	if oldOp == "-" && newOp == "-" {
		_, _ = fmt.Fprintln(stderr, "svnfld: only one side of diff may be stdin (-)")
		return ExitUsage
	}
	var at hl7.Path
	if fl.at != "" {
		var err error
		at, err = hl7.ParsePath(fl.at)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "svnfld: --at %q: %v\n", fl.at, err)
			return ExitUsage
		}
	}

	oldMsgs, err := load(oldOp, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}
	newMsgs, err := load(newOp, stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "svnfld: %v\n", err)
		return ExitUsage
	}
	reportDiagnostics(stderr, oldMsgs)
	reportDiagnostics(stderr, newMsgs)

	batch := len(oldMsgs) > 1 || len(newMsgs) > 1
	total := 0
	matchedAny := false
	n := max(len(oldMsgs), len(newMsgs))
	for i := 0; i < n; i++ {
		idx := i + 1
		switch {
		case i < len(oldMsgs) && i < len(newMsgs):
			var changes []hl7.Change
			if fl.at != "" {
				matchedAny = matchedAny || len(oldMsgs[i].Resolve(at)) > 0 || len(newMsgs[i].Resolve(at)) > 0
				changes = hl7.DiffAt(oldMsgs[i], newMsgs[i], at)
			} else {
				changes = hl7.Diff(oldMsgs[i], newMsgs[i])
			}
			for _, c := range changes {
				total++
				if fl.json {
					writeDiffJSON(stdout, c, idx, opts.StdoutIsTerminal)
				} else {
					writeDiffLine(stdout, c, idx, batch, opts.StdoutIsTerminal)
				}
			}
		case i < len(oldMsgs):
			total++
			writeUnpairedMessage(stdout, idx, false, oldMsgs[i].Serialize(), fl.json, opts.StdoutIsTerminal)
		default:
			total++
			writeUnpairedMessage(stdout, idx, true, newMsgs[i].Serialize(), fl.json, opts.StdoutIsTerminal)
		}
	}
	if fl.at != "" && !matchedAny {
		_, _ = fmt.Fprintf(stderr, "svnfld: --at %q matched nothing in either input\n", fl.at)
	}
	if total > 0 {
		return ExitNoMatch
	}
	return ExitOK
}

// writeDiffLine writes one change in the human-readable form: `~ PATH: OLD
// -> NEW` for a changed value, `+ PATH: NEW` for an added element, `- PATH:
// OLD` for a removed one, `~ PATH: moved` for a moved segment, each prefixed
// with `message N: ` when either input holds multiple messages. On a terminal
// the whole line is escaped so message text cannot control it.
func writeDiffLine(w io.Writer, c hl7.Change, idx int, batch, terminal bool) {
	prefix := ""
	if batch {
		prefix = "message " + strconv.Itoa(idx) + ": "
	}
	var line string
	switch c.Kind {
	case hl7.ChangeChanged:
		line = prefix + "~ " + c.Path.String() + ": " + c.Old + " -> " + c.New
	case hl7.ChangeAdded:
		line = prefix + "+ " + c.Path.String() + ": " + c.New
	case hl7.ChangeRemoved:
		line = prefix + "- " + c.Path.String() + ": " + c.Old
	case hl7.ChangeMoved:
		line = prefix + "~ " + c.Path.String() + ": moved"
	}
	writeTextLine(w, line, terminal)
}

// writeUnpairedMessage writes a message present on only one side of a batch
// pairing: `message N: + (message)` or `message N: - (message)` in human
// form, or a change object with an empty path and the raw source on one side
// in JSON form.
func writeUnpairedMessage(w io.Writer, idx int, added bool, src []byte, asJSON, terminal bool) {
	if asJSON {
		c := hl7.Change{Path: hl7.Path{}, Kind: hl7.ChangeRemoved, Old: string(src)}
		if added {
			c.Kind = hl7.ChangeAdded
			c.Old, c.New = "", string(src)
		}
		writeDiffJSON(w, c, idx, terminal)
		return
	}
	line := "message " + strconv.Itoa(idx) + ": - (message)"
	if added {
		line = "message " + strconv.Itoa(idx) + ": + (message)"
	}
	writeTextLine(w, line, terminal)
}

// writeDiffJSON writes one change as a single NDJSON object with the fields
// path, kind, old, new, and message, in that order. On a terminal, DEL and C1
// control characters are written as JSON \u escapes.
func writeDiffJSON(w io.Writer, c hl7.Change, idx int, terminal bool) {
	b := make([]byte, 0, 64)
	b = append(b, `{"path":`...)
	b = appendQuoted(b, c.Path.String())
	b = append(b, `,"kind":`...)
	b = appendQuoted(b, string(c.Kind))
	b = append(b, `,"old":`...)
	b = appendQuoted(b, c.Old)
	b = append(b, `,"new":`...)
	b = appendQuoted(b, c.New)
	b = append(b, `,"message":`...)
	b = strconv.AppendInt(b, int64(idx), 10)
	b = append(b, '}', '\n')
	if terminal {
		b = escapeJSONControl(b)
	}
	_, _ = w.Write(b)
}

// writeTextLine writes one output line, escaping control characters on a
// terminal and writing the exact bytes in a pipe.
func writeTextLine(w io.Writer, line string, terminal bool) {
	if terminal {
		line = termtext.Value([]byte(line))
	}
	_, _ = io.WriteString(w, line+"\n")
}
