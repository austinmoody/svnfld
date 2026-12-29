package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// diffFixturePath is the path of one testdata/diff fixture.
func diffFixturePath(name string) string {
	return filepath.Join("..", "..", "testdata", "diff", name)
}

// diffCase is one row of a diff subcommand table.
type diffCase struct {
	name     string
	args     []string
	stdin    string // literal stdin
	terminal bool
	wantOut  string   // exact stdout, unless outHas is set
	outHas   []string // substrings stdout must contain
	errHas   []string // substrings stderr must contain
	exit     int
}

// runDiffCases runs the table through Run.
func runDiffCases(t *testing.T, cases []diffCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			exit := Run(tc.args, strings.NewReader(tc.stdin), &stdout, &stderr,
				Options{Version: "1.2.3", StdoutIsTerminal: tc.terminal, StdinIsTerminal: false})
			if exit != tc.exit {
				t.Errorf("exit = %d, want %d\nstdout: %q\nstderr: %q", exit, tc.exit, stdout.String(), stderr.String())
			}
			if tc.outHas == nil && stdout.String() != tc.wantOut {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantOut)
			}
			for _, s := range tc.outHas {
				if !strings.Contains(stdout.String(), s) {
					t.Errorf("stdout %q does not contain %q", stdout.String(), s)
				}
			}
			for _, s := range tc.errHas {
				if !strings.Contains(stderr.String(), s) {
					t.Errorf("stderr %q does not contain %q", stderr.String(), s)
				}
			}
		})
	}
}

// writeTemp writes content to a file in dir and returns its path.
func writeTemp(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiffSubcommand(t *testing.T) {
	dir2 := t.TempDir()
	vc := diffFixturePath("oru_value_change.hl7")
	vcn := diffFixturePath("oru_value_change_new.hl7")
	added := diffFixturePath("oru_added_segment.hl7")
	addedN := diffFixturePath("oru_added_segment_new.hl7")
	removed := diffFixturePath("oru_removed_segment.hl7")
	removedN := diffFixturePath("oru_removed_segment_new.hl7")
	moved := diffFixturePath("rsp_moved_segment.hl7")
	movedN := diffFixturePath("rsp_moved_segment_new.hl7")
	rep := diffFixturePath("rsp_repetition_change.hl7")
	repN := diffFixturePath("rsp_repetition_change_new.hl7")
	batch5 := diffFixturePath("batch_five.hl7")
	batch4 := diffFixturePath("batch_four.hl7")

	runDiffCases(t, []diffCase{
		{
			name:    "two files, value change",
			args:    []string{"diff", vc, vcn},
			wantOut: "~ PID-8: M -> F\n",
			exit:    ExitNoMatch,
		},
		{
			name:     "diff dispatches in an interactive terminal",
			args:     []string{"diff", vc, vcn},
			terminal: true,
			wantOut:  "~ PID-8: M -> F\n",
			exit:     ExitNoMatch,
		},
		{
			name:    "same file twice: no output, exit 0",
			args:    []string{"diff", vc, vc},
			wantOut: "",
			exit:    ExitOK,
		},
		{
			name:    "stdin on the left",
			args:    []string{"diff", "-", vcn},
			stdin:   readFile(t, vc),
			wantOut: "~ PID-8: M -> F\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "stdin on the right",
			args:    []string{"diff", vc, "-"},
			stdin:   readFile(t, vcn),
			wantOut: "~ PID-8: M -> F\n",
			exit:    ExitNoMatch,
		},
		{
			name:   "both sides stdin is a usage error",
			args:   []string{"diff", "-", "-"},
			stdin:  "x",
			errHas: []string{"only one side", "stdin"},
			exit:   ExitUsage,
		},
		{
			name:   "empty operand is a usage error",
			args:   []string{"diff", "", vcn},
			errHas: []string{"empty"},
			exit:   ExitUsage,
		},
		{
			name:   "one operand is a usage error",
			args:   []string{"diff", vc},
			errHas: []string{"two operands", "got 1"},
			exit:   ExitUsage,
		},
		{
			name:   "three operands are a usage error",
			args:   []string{"diff", vc, vcn, vc},
			errHas: []string{"two operands", "got 3"},
			exit:   ExitUsage,
		},
		{
			name:   "-f is rejected",
			args:   []string{"diff", "-f", vc, vcn},
			errHas: []string{"-f is not valid for diff"},
			exit:   ExitUsage,
		},
		{
			name:   "unreadable input is a usage error",
			args:   []string{"diff", "/nonexistent/nope.hl7", vcn},
			errHas: []string{"nope.hl7"},
			exit:   ExitUsage,
		},
		{
			name:    "added segment line",
			args:    []string{"diff", added, addedN},
			wantOut: "+ NTE: NTE|1||ADDED\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "removed segment line",
			args:    []string{"diff", removed, removedN},
			wantOut: "- SPM[2]: SPM|1|SpecimenID||BLD|||||||P||||||20141006053500+0700|20141006082100+0700||Y||||||1\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "moved segment line",
			args:    []string{"diff", moved, movedN},
			wantOut: "~ PD1: moved\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "repetition added line",
			args:    []string{"diff", rep, repN},
			wantOut: "+ PID-3(3): 111^^^MYEHR^MR\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "delimiter-only pair changes MSH-1 and MSH-2",
			args:    []string{"diff", fixturePath("rsp_k11.hl7"), fixturePath("nonstandard_delims.hl7")},
			wantOut: "~ MSH-1: | -> #\n~ MSH-2: ^~\\& -> *+!%\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "json NDJSON single change",
			args:    []string{"diff", vc, vcn, "--json"},
			wantOut: `{"path":"PID-8","kind":"changed","old":"M","new":"F","message":1}` + "\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "json identical inputs: no output, exit 0",
			args:    []string{"diff", vc, vc, "--json"},
			wantOut: "",
			exit:    ExitOK,
		},
		{
			name:   "batch pairing reports the unpaired message",
			args:   []string{"diff", batch5, batch4},
			outHas: []string{"message 5: - (message)\n"},
			exit:   ExitNoMatch,
		},
		{
			name:   "batch json unpaired message",
			args:   []string{"diff", batch5, batch4, "--json"},
			outHas: []string{`"path":"","kind":"removed","old":"MSH|`, `"new":"","message":5}`},
			exit:   ExitNoMatch,
		},
		{
			name:    "--at restricts to the subtree",
			args:    []string{"diff", vc, vcn, "--at", "PID-8"},
			wantOut: "~ PID-8: M -> F\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "--at with no changes under the path",
			args:    []string{"diff", vc, vcn, "--at", "PID-5"},
			wantOut: "",
			exit:    ExitOK,
		},
		{
			name:    "--at matching nothing: empty stdout, stderr note, exit 0",
			args:    []string{"diff", vc, vcn, "--at", "ZZZ-1"},
			wantOut: "",
			errHas:  []string{"matched nothing"},
			exit:    ExitOK,
		},
		{
			name:    "--at with unequal batches and no match anywhere: empty stdout, exit 0",
			args:    []string{"diff", batch5, batch4, "--at", "ZZZ-1"},
			wantOut: "",
			errHas:  []string{"matched nothing"},
			exit:    ExitOK,
		},
		{
			name:   "--at empty value is a usage error",
			args:   []string{"diff", vc, vcn, "--at", ""},
			errHas: []string{"--at"},
			exit:   ExitUsage,
		},
		{
			name:   "-f empty is still rejected",
			args:   []string{"diff", "-f", "", vc, vcn},
			errHas: []string{"-f is not valid for diff"},
			exit:   ExitUsage,
		},
		{
			name:   "--at malformed path is a usage error",
			args:   []string{"diff", vc, vcn, "--at", "PID-"},
			errHas: []string{"PID-", "field number"},
			exit:   ExitUsage,
		},
		{
			name:    "--at added parent reports at its own path",
			args:    []string{"diff", added, addedN, "--at", "NTE-3"},
			wantOut: "+ NTE-3: ADDED\n",
			exit:    ExitNoMatch,
		},
		{
			name:   "diagnostics on stderr do not change the exit status",
			args:   []string{"diff", fixturePath("garbage.hl7"), fixturePath("garbage.hl7")},
			errHas: []string{"old: missingHeaderSegment", "new: missingHeaderSegment"},
			exit:   ExitOK,
		},
		{
			name:   "unknown MSH-12 warns on both sides like query mode",
			args:   []string{"diff", writeTemp(t, dir2, "noversion.hl7", "MSH|^~\\&|A\rPID|1||X\r"), writeTemp(t, dir2, "noversion2.hl7", "MSH|^~\\&|A\rPID|1||X\r")},
			errHas: []string{"old: unknownVersion", "new: unknownVersion"},
			exit:   ExitOK,
		},
		{
			name:   "diagnostics plus differences: exit 1, both streams used",
			args:   []string{"diff", fixturePath("garbage.hl7"), fixturePath("vxu_v04.hl7")},
			outHas: []string{"+ MSH: "},
			errHas: []string{"No MSH segment found"},
			exit:   ExitNoMatch,
		},
	})
}

// readFile reads a fixture file for use as stdin.
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestDiffInlinePairs covers cases that need two crafted inputs, written to
// temp files.
func TestDiffInlinePairs(t *testing.T) {
	dir := t.TempDir()
	msh := "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\r"

	// Two two-message batches differing only inside message 2.
	msg1 := "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||ONE\rNTE|1||NOTE\r"
	msg2 := "MSH|^~\\&|A|B|||20240101||ADT^A01|2|P|2.5.1\rPID|1||TWO\r"
	batchA := writeTemp(t, dir, "batch_a.hl7", msg1+msg2)
	batchB := writeTemp(t, dir, "batch_b.hl7", msg1+"MSH|^~\\&|A|B|||20240101||ADT^A01|2|P|2.5.1\rPID|1||TWO_B\r")
	// OLD holds two messages, NEW one; the path exists only in message 1.
	batchC := writeTemp(t, dir, "batch_c.hl7", msg1)
	// An envelope-only input yields zero messages.
	envelopeOnly := writeTemp(t, dir, "envelope_only.hl7", "FHS|^~\\&|A\rBHS|^~\\&|A\rBTS|1|\rFTS|1|\r")
	single := writeTemp(t, dir, "single.hl7", msh+"PID|1||X\r")
	runDiffCases(t, []diffCase{
		{
			name:    "change inside a paired batch message is prefixed",
			args:    []string{"diff", batchA, batchB},
			wantOut: "message 2: ~ PID-3: TWO -> TWO_B\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "--at skips an unpaired message that does not contain the path",
			args:    []string{"diff", batchA, batchC, "--at", "NTE-1"},
			wantOut: "",
			exit:    ExitOK,
		},
		{
			name:    "--at reports an unpaired message's matched elements at their own paths",
			args:    []string{"diff", writeTemp(t, dir, "batch_d.hl7", msg1+"MSH|^~\\&|A|B|||20240101||ADT^A01|2|P|2.5.1\rPID|1||TWO\rNTE|1||OTHER\r"), batchC, "--at", "NTE-3"},
			wantOut: "message 2: - NTE-3: OTHER\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "--at unpaired message as json has a real path",
			args:    []string{"diff", writeTemp(t, dir, "batch_e.hl7", msg1+"MSH|^~\\&|A|B|||20240101||ADT^A01|2|P|2.5.1\rPID|1||TWO\rNTE|1||OTHER\r"), batchC, "--at", "NTE-3", "--json"},
			wantOut: `{"path":"NTE-3","kind":"removed","old":"OTHER","new":"","message":2}` + "\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "envelope-only input against itself: exit 0, no output",
			args:    []string{"diff", envelopeOnly, envelopeOnly},
			wantOut: "",
			exit:    ExitOK,
		},
		{
			name:    "envelope-only old input reports the new message as added",
			args:    []string{"diff", envelopeOnly, single},
			wantOut: "message 1: + (message)\n",
			exit:    ExitNoMatch,
		},
	})

	// A value change at a split leaf renders the leaf's canonical path.
	oldPath := writeTemp(t, dir, "old.hl7", msh+"PID|1||X||EVE^A^L\r")
	newPath := writeTemp(t, dir, "new.hl7", msh+"PID|1||X||ADAM^A^L\r")
	runDiffCases(t, []diffCase{
		{
			name:    "value change at PID-5.1",
			args:    []string{"diff", oldPath, newPath},
			wantOut: "~ PID-5.1: EVE -> ADAM\n",
			exit:    ExitNoMatch,
		},
		{
			name:    "same change as json",
			args:    []string{"diff", oldPath, newPath, "--json"},
			wantOut: `{"path":"PID-5.1","kind":"changed","old":"EVE","new":"ADAM","message":1}` + "\n",
			exit:    ExitNoMatch,
		},
	})

	// DEL and C1 control characters in a changed value.
	delOld := writeTemp(t, dir, "del_old.hl7", msh+"PID|1||A\x7fB\xc2\x85C\r")
	delNew := writeTemp(t, dir, "del_new.hl7", msh+"PID|1||A\x7fB\xc2\x85D\r")
	runDiffCases(t, []diffCase{
		{
			name:     "terminal human output escapes control characters",
			args:     []string{"diff", delOld, delNew},
			terminal: true,
			wantOut:  `~ PID-3: A\x7fB\u0085C -> A\x7fB\u0085D` + "\n",
			exit:     ExitNoMatch,
		},
		{
			name:    "pipe human output keeps exact bytes",
			args:    []string{"diff", delOld, delNew},
			wantOut: "~ PID-3: A\x7fB\xc2\x85C -> A\x7fB\xc2\x85D\n",
			exit:    ExitNoMatch,
		},
		{
			name:     "terminal json escapes DEL and C1 as \\u escapes",
			args:     []string{"diff", delOld, delNew, "--json"},
			terminal: true,
			wantOut:  `{"path":"PID-3","kind":"changed","old":"A\u007fB\u0085C","new":"A\u007fB\u0085D","message":1}` + "\n",
			exit:     ExitNoMatch,
		},
		{
			name:    "pipe json keeps exact bytes",
			args:    []string{"diff", delOld, delNew, "--json"},
			wantOut: "{\"path\":\"PID-3\",\"kind\":\"changed\",\"old\":\"A\x7fB\xc2\x85C\",\"new\":\"A\x7fB\xc2\x85D\",\"message\":1}\n",
			exit:    ExitNoMatch,
		},
	})

	// Binary garbage on both sides: never a usage error, never a crash.
	garbageOld := writeTemp(t, dir, "g_old.hl7", "\x00\xff\xfe\x0bhalf a segment\r\x80\x81")
	garbageNew := writeTemp(t, dir, "g_new.hl7", "\x00\xff\xfe\x0bhalf a segment\r\x80\x82")
	runDiffCases(t, []diffCase{
		{
			name:   "binary garbage inputs exit 0 or 1, never 2",
			args:   []string{"diff", garbageOld, garbageNew},
			outHas: []string{"- "},
			exit:   ExitNoMatch,
		},
		{
			name:    "empty inputs exit 0",
			args:    []string{"diff", writeTemp(t, dir, "e1.hl7", ""), writeTemp(t, dir, "e2.hl7", "")},
			wantOut: "",
			exit:    ExitOK,
		},
	})
}
