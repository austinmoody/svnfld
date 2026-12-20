package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runCase is one row of a Run table.
type runCase struct {
	name       string
	args       []string
	stdin      string // literal stdin; fixture takes precedence
	fixture    string // corpus file name read into stdin
	noStdin    bool   // stdin must not be read at all
	terminal   bool
	wantOut    string   // exact stdout, unless wantOutContains is set
	wantOutHas []string // substrings stdout must contain
	wantOutNot []string // substrings stdout must not contain
	wantErrHas []string // substrings stderr must contain
	wantErrNot []string // substrings stderr must not contain
	wantExit   int
}

// failReader fails the test if anything reads from it.
type failReader struct{ t *testing.T }

func (r failReader) Read([]byte) (int, error) {
	r.t.Fatal("stdin was read before dispatch decided it should be")
	return 0, io.EOF
}

func fixturePath(name string) string {
	return filepath.Join("..", "..", "testdata", "corpus", name)
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(fixturePath(name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func runTable(t *testing.T, cases []runCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdin io.Reader = strings.NewReader(tc.stdin)
			if tc.fixture != "" {
				stdin = bytes.NewReader(fixture(t, tc.fixture))
			}
			if tc.noStdin {
				stdin = failReader{t}
			}
			var stdout, stderr bytes.Buffer
			exit := Run(tc.args, stdin, &stdout, &stderr, Options{Version: "1.2.3", StdoutIsTerminal: tc.terminal, StdinIsTerminal: tc.noStdin})
			if exit != tc.wantExit {
				t.Errorf("exit = %d, want %d\nstdout: %q\nstderr: %q", exit, tc.wantExit, stdout.String(), stderr.String())
			}
			if tc.wantOutHas == nil && stdout.String() != tc.wantOut {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantOut)
			}
			for _, s := range tc.wantOutHas {
				if !strings.Contains(stdout.String(), s) {
					t.Errorf("stdout %q does not contain %q", stdout.String(), s)
				}
			}
			for _, s := range tc.wantOutNot {
				if strings.Contains(stdout.String(), s) {
					t.Errorf("stdout %q contains %q", stdout.String(), s)
				}
			}
			for _, s := range tc.wantErrHas {
				if !strings.Contains(stderr.String(), s) {
					t.Errorf("stderr %q does not contain %q", stderr.String(), s)
				}
			}
			for _, s := range tc.wantErrNot {
				if strings.Contains(stderr.String(), s) {
					t.Errorf("stderr %q contains %q", stderr.String(), s)
				}
			}
		})
	}
}

const versionLine = "svnfld 1.2.3 — Sevenfold, an HL7v2 viewer, editor, and query tool\n"

func TestVersion(t *testing.T) {
	runTable(t, []runCase{
		{name: "version", args: []string{"--version"}, noStdin: true, terminal: true, wantOut: versionLine},
		{name: "version wins over everything", args: []string{"PID-5.1", "--version", "--json"}, noStdin: true, wantOut: versionLine},
	})
	var out bytes.Buffer
	Run([]string{"--version"}, failReader{t}, &out, io.Discard, Options{})
	if got := out.String(); got != "svnfld dev — Sevenfold, an HL7v2 viewer, editor, and query tool\n" {
		t.Errorf("unset version printed %q", got)
	}
}

func TestArgumentOrdering(t *testing.T) {
	want := "Snow\n"
	vxu := fixturePath("vxu_v04.hl7")
	runTable(t, []runCase{
		{name: "path then -f", args: []string{"PID-5.1", "-f", vxu}, noStdin: true, terminal: true, wantOut: want},
		{name: "-f then path", args: []string{"-f", vxu, "PID-5.1"}, noStdin: true, terminal: true, wantOut: want},
		{name: "-f=value then path", args: []string{"-f=" + vxu, "PID-5.1"}, noStdin: true, terminal: true, wantOut: want},
		{name: "double-dash flags", args: []string{"--raw", "PID-5.1", "--f", vxu}, noStdin: true, terminal: true, wantOut: want},
		{name: "path after --", args: []string{"-f", vxu, "--", "PID-5.1"}, noStdin: true, terminal: true, wantOut: want},
		{name: "hl7-version=value", args: []string{"--hl7-version=2.5.1", "PID-5.1", "-f", vxu}, noStdin: true, terminal: true, wantOut: want},
		{name: "two positionals", args: []string{"PID-5.1", "PID-5.2", "-f", vxu}, noStdin: true, wantErrHas: []string{"PID-5.2", "only one path"}, wantExit: ExitUsage},
		{name: "two positionals after --", args: []string{"-f", vxu, "--", "PID-5.1", "PID-5.2"}, noStdin: true, wantErrHas: []string{"only one path"}, wantExit: ExitUsage},
	})
}

func TestDispatch(t *testing.T) {
	runTable(t, []runCase{
		{name: "unknown flag", args: []string{"--frobnicate"}, noStdin: true, wantErrHas: []string{"frobnicate"}, wantExit: ExitUsage},
		{name: "help exits 0", args: []string{"-h"}, noStdin: true, wantErrHas: []string{"usage:", "interactive viewer"}, wantExit: ExitOK},
		{name: "interactive with no arguments", args: nil, noStdin: true, terminal: true, wantErrHas: []string{"usage:"}, wantExit: ExitUsage},
		{name: "piped with no path and no json", args: nil, noStdin: true, terminal: false, wantErrHas: []string{"usage:"}, wantExit: ExitUsage},
		{name: "piped with only --all", args: []string{"--all"}, noStdin: true, terminal: false, wantErrHas: []string{"usage:"}, wantExit: ExitUsage},
		{name: "interactive with only --all", args: []string{"--all"}, noStdin: true, terminal: true, wantErrHas: []string{"usage:"}, wantExit: ExitUsage},
		{name: "send without address", args: []string{"send"}, noStdin: true, wantErrHas: []string{"send: address is required"}, wantExit: ExitUsage},
		{name: "listen without address", args: []string{"listen"}, noStdin: true, wantErrHas: []string{"listen: address is required"}, wantExit: ExitUsage},
		{name: "subcommand-like word is a path", args: []string{"sent-0", "-f", "x"}, noStdin: true, wantErrHas: []string{"sent-0"}, wantExit: ExitUsage},
		{name: "help lists subcommands", args: []string{"-h"}, noStdin: true, wantErrHas: []string{"svnfld send HOST:PORT", "svnfld listen", "4 transport"}, wantExit: ExitOK},
		{name: "malformed path", args: []string{"PID-0"}, noStdin: true, wantErrHas: []string{"PID-0"}, wantExit: ExitUsage},
		{name: "unsupported hl7-version", args: []string{"--hl7-version", "2.9", "PID-5.1"}, noStdin: true, wantErrHas: []string{"2.9", "2.3, 2.3.1, 2.4, 2.5, 2.5.1"}, wantExit: ExitUsage},
		{name: "ndjson without json", args: []string{"--ndjson"}, noStdin: true, wantErrHas: []string{"--ndjson requires --json"}, wantExit: ExitUsage},
		{name: "missing file", args: []string{"PID-5.1", "-f", "/nonexistent/nope.hl7"}, noStdin: true, wantErrHas: []string{"nope.hl7"}, wantExit: ExitUsage},
		{name: "piped output selects CLI", args: []string{"--json"}, fixture: "vxu_v04.hl7", wantOutHas: []string{`"MSH.9.1":"VXU"`}, wantExit: ExitOK},
	})
}

func TestInput(t *testing.T) {
	vxu := fixturePath("vxu_v04.hl7")
	var fromFile, fromStdin bytes.Buffer
	Run([]string{"--json", "-f", vxu}, failReader{t}, &fromFile, io.Discard, Options{})
	Run([]string{"--json"}, bytes.NewReader(fixture(t, "vxu_v04.hl7")), &fromStdin, io.Discard, Options{})
	if fromFile.String() != fromStdin.String() {
		t.Errorf("file and stdin output differ:\n%s\n%s", fromFile.String(), fromStdin.String())
	}
	runTable(t, []runCase{
		{name: "-f - is stdin", args: []string{"MSH-9.1", "-f", "-"}, fixture: "vxu_v04.hl7", wantOut: "VXU\n"},
		{name: "mllp framed", args: []string{"PID-3"}, stdin: "\x0bMSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||X\r\x1c\r", wantOut: "X\n"},
		{name: "two mllp frames without trailing CRs", args: []string{"MSH-10", "--all"}, stdin: "\x0bMSH|^~\\&|A|B|||20240101||ADT^A01|CTL1|P|2.5.1\rPID|1||X\x1c\r\x0bMSH|^~\\&|A|B|||20240101||ADT^A01|CTL2|P|2.5.1\rPID|1||Y\x1c\r", wantOut: "CTL1\nCTL2\n"},
		{name: "batch envelopes skipped", args: []string{"MSH-3.1", "--all"}, fixture: "batch.hl7", wantOut: strings.Repeat("WIR11.3.2\n", 5)},
		{name: "envelope segments never queried", args: []string{"FHS-3", "--all"}, fixture: "batch.hl7", wantExit: ExitNoMatch},
		{name: "unknown version diagnostic", args: []string{"PID-1"}, stdin: "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|9.9\rPID|1", wantOut: "1\n", wantErrHas: []string{"unknownVersion", "9.9", "2.5.1"}},
		{name: "override suppresses diagnostic", args: []string{"PID-1", "--hl7-version", "2.5.1"}, stdin: "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|9.9\rPID|1", wantOut: "1\n", wantErrNot: []string{"unknownVersion"}},
	})
}

func TestDiagnosticsAndStrict(t *testing.T) {
	shortMSH2 := "MSH|^|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||||SMITH^JOHN"
	twoMessages := "MSH|^|A\rPID|1\rMSH|^~\\&|B|C|||20240101||ADT^A01|1|P|2.5.1\rPID|2"
	runTable(t, []runCase{
		{name: "no MSH json keeps stdout clean", args: []string{"--json"}, stdin: "PID|1||X||SMITH^JOHN", wantOut: `{"PID.1":"1","PID.3":"X","PID.5.1":"SMITH","PID.5.2":"JOHN"}` + "\n", wantErrHas: []string{"missingHeaderSegment"}},
		{name: "strict prints value and exits 3", args: []string{"PID-5.1", "--strict"}, stdin: shortMSH2, wantOut: "SMITH\n", wantErrHas: []string{"incompleteEncodingCharacters"}, wantExit: ExitStrict},
		{name: "strict beats no-match", args: []string{"ZZZ-1", "--strict"}, stdin: shortMSH2, wantExit: ExitStrict},
		{name: "strict on clean fixture", args: []string{"PID-5.1", "--strict"}, fixture: "vxu_v04.hl7", wantOut: "Snow\n"},
		{name: "strict no match clean", args: []string{"ZZZ-1", "--strict"}, fixture: "vxu_v04.hl7", wantExit: ExitNoMatch},
		{name: "multi-message prefix", args: []string{"PID-1", "--all"}, stdin: twoMessages, wantOut: "1\n2\n", wantErrHas: []string{"message 1: incompleteEncodingCharacters"}},
		{name: "unqueried message diagnostics stay silent", args: []string{"PID-1"}, stdin: "MSH|^~\\&|B|C|||20240101||ADT^A01|1|P|2.5.1\rPID|2\rMSH|^|A\rPID|1", wantOut: "2\n", wantErrNot: []string{"incompleteEncodingCharacters"}},
		{name: "strict ignores unqueried messages", args: []string{"PID-1", "--strict"}, stdin: "MSH|^~\\&|B|C|||20240101||ADT^A01|1|P|2.5.1\rPID|2\rMSH|^|A\rPID|1", wantOut: "2\n"},
		{name: "empty stdin", args: []string{"PID-5.1"}, stdin: "", wantErrHas: []string{"emptyInput"}, wantExit: ExitNoMatch},
		{name: "empty stdin strict", args: []string{"PID-5.1", "--strict"}, stdin: "", wantExit: ExitStrict},
	})
}

func TestQueryVXU(t *testing.T) {
	pid := ""
	src := string(fixture(t, "vxu_v04.hl7"))
	if i := strings.Index(src, "PID|"); i >= 0 {
		pid = src[i : i+strings.Index(src[i:], "\r")]
	}
	runTable(t, []runCase{
		{name: "MSH-9.1", args: []string{"MSH-9.1"}, fixture: "vxu_v04.hl7", wantOut: "VXU\n"},
		{name: "PID-5.1", args: []string{"PID-5.1"}, fixture: "vxu_v04.hl7", wantOut: "Snow\n"},
		{name: "OBX[*]-3.1", args: []string{"OBX[*]-3.1"}, fixture: "vxu_v04.hl7", wantOut: "64994-7\n30956-7\n29768-9\n29769-7\n"},
		{name: "OBX[2]-3.1", args: []string{"OBX[2]-3.1"}, fixture: "vxu_v04.hl7", wantOut: "30956-7\n"},
		{name: "PID-3(*).1", args: []string{"PID-3(*).1"}, fixture: "rsp_k11.hl7", wantOut: "123456\n987633\n"},
		{name: "whole segment", args: []string{"PID"}, fixture: "vxu_v04.hl7", wantOut: pid + "\n"},
		{name: "MSH-1", args: []string{"MSH-1"}, fixture: "vxu_v04.hl7", wantOut: "|\n"},
		{name: "MSH-2", args: []string{"MSH-2"}, fixture: "vxu_v04.hl7", wantOut: "^~\\&\n"},
		{name: "MSH-2.1", args: []string{"MSH-2.1"}, fixture: "vxu_v04.hl7", wantExit: ExitNoMatch},
		{name: "no match", args: []string{"ZZZ-1"}, fixture: "vxu_v04.hl7", wantExit: ExitNoMatch},
		{name: "field beyond end", args: []string{"PID-99"}, fixture: "vxu_v04.hl7", wantExit: ExitNoMatch},
	})
}

func TestQueryLiterals(t *testing.T) {
	escaped := "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||X||Smith \\T\\ Jones"
	runTable(t, []runCase{
		{name: "decoded", args: []string{"PID-5"}, stdin: escaped, wantOut: "Smith & Jones\n"},
		{name: "raw", args: []string{"PID-5", "--raw"}, stdin: escaped, wantOut: "Smith \\T\\ Jones\n"},
		{name: "whole segment is never decoded", args: []string{"PID"}, stdin: escaped, wantOut: "PID|1||X||Smith \\T\\ Jones\n"},
		{name: "empty match prints empty line", args: []string{"PID-5.3"}, stdin: "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||X||SMITH^JOHN^", wantOut: "\n"},
		{name: "nonstandard delimiters", args: []string{"PID-5.1"}, fixture: "nonstandard_delims.hl7", wantOut: "Child\n"},
		{name: "garbage", args: []string{"PID-5.1"}, fixture: "garbage.hl7", wantErrHas: []string{":"}, wantExit: ExitNoMatch},
		{name: "truncated does not panic", args: []string{"MSH-9.1"}, fixture: "truncated.hl7", wantOutHas: []string{""}},
		{name: "crlf endings", args: []string{"MSH-9.1"}, fixture: "crlf_endings.hl7", wantOutHas: []string{"\n"}},
	})
	zHeavy := "MSH|^~\\&|A|B|||20240101||ADT^A08|Z1|P|2.3\rPID|1||X\rZB1|1|BILLING^SPECIAL|42&SUB1&SUB2^COMP2|Y\rZB2|9|~REP1~REP2~REP3|TRAILING~\rZXX|"
	inputs := map[string][]byte{"truncated.hl7": fixture(t, "truncated.hl7"), "crlf_endings.hl7": fixture(t, "crlf_endings.hl7"), "z-heavy": []byte(zHeavy)}
	for name, input := range inputs {
		var out bytes.Buffer
		exit := Run([]string{"--json"}, bytes.NewReader(input), &out, io.Discard, Options{})
		if exit != ExitOK || !json.Valid(out.Bytes()) {
			t.Errorf("%s --json: exit %d, valid JSON %v", name, exit, json.Valid(out.Bytes()))
		}
	}
}

func TestQueryBatch(t *testing.T) {
	three := "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||X\rMSH|^~\\&|A|B|||20240101||ADT^A01|2|P|2.5.1\rPID|2||Y||ONLY\rMSH|^~\\&|A|B|||20240101||ADT^A01|3|P|2.5.1\rPID|3||Z"
	runTable(t, []runCase{
		{name: "first only", args: []string{"PID-5.1"}, fixture: "batch.hl7", wantOut: "ZTEST\n"},
		{name: "all", args: []string{"PID-7", "--all"}, fixture: "batch.hl7", wantOut: "20180808\n20180808\n20180808678923411\n20180808\n20180808\n"},
		{name: "middle match only", args: []string{"PID-5", "--all"}, stdin: three, wantOut: "ONLY\n"},
		{name: "no match anywhere", args: []string{"ZZZ-1", "--all"}, stdin: three, wantExit: ExitNoMatch},
	})
}

func TestJSONShapes(t *testing.T) {
	one := "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rOBX|1|ST|X^Y||v"
	two := one + "\rOBX|2|ST|Z^W||w"
	runTable(t, []runCase{
		{name: "vxu keys", args: []string{"--json"}, fixture: "vxu_v04.hl7", wantOutHas: []string{
			`"MSH.9.1":"VXU"`, `"PID.5.1":"Snow"`, `"PID.3.1":"D26376273"`,
			`"OBX[1].3.1":"64994-7"`, `"OBX[2].3.1":"30956-7"`, `"MSH.1":"|"`, `"MSH.2":"^~\\&"`, `"PID.8":"F"`,
		}, wantOutNot: []string{`"PID.8.1"`, `"PID[1]`, `"MSH.2.1"`, `"PID.5[1]`}},
		{name: "repetition keys", args: []string{"--json"}, fixture: "rsp_k11.hl7", wantOutHas: []string{
			`"PID.3[1].1":"123456"`, `"PID.3[2].1":"987633"`,
		}},
		{name: "empty leaves omitted", args: []string{"--json"}, stdin: "MSH|^~\\&|A\rPID|1||||SMITH^^JOHN", wantOutHas: []string{`"PID.5.1":"SMITH","PID.5.3":"JOHN"`}},
		{name: "decoded", args: []string{"PID-5", "--json"}, stdin: "MSH|^~\\&|A\rPID|1||X||Smith \\T\\ Jones", wantOut: `{"PID.5":"Smith & Jones"}` + "\n"},
		{name: "raw", args: []string{"PID-5", "--json", "--raw"}, stdin: "MSH|^~\\&|A\rPID|1||X||Smith \\T\\ Jones", wantOut: `{"PID.5":"Smith \\T\\ Jones"}` + "\n"},
		{name: "subcomponents", args: []string{"ZZZ", "--json"}, stdin: "MSH|^~\\&|A\rZZZ|A&B", wantOut: `{"ZZZ.1.1.1":"A","ZZZ.1.1.2":"B"}` + "\n"},
		{name: "subcomponent under unsplit component by path", args: []string{"ZZZ-1.1.2", "--json"}, stdin: "MSH|^~\\&|A\rZZZ|A&B", wantOut: `{"ZZZ.1.1.2":"B"}` + "\n"},
		{name: "leaf path", args: []string{"PID-5.1", "--json"}, fixture: "vxu_v04.hl7", wantOut: `{"PID.5.1":"Snow"}` + "\n"},
		{name: "segment path expands", args: []string{"PID", "--json"}, stdin: "MSH|^~\\&|A\rPID|1||X||SMITH^JOHN", wantOut: `{"PID.1":"1","PID.3":"X","PID.5.1":"SMITH","PID.5.2":"JOHN"}` + "\n"},
		{name: "unsplit descent by path", args: []string{"PID-3.1", "--json"}, stdin: "MSH|^~\\&|A\rPID|1||X", wantOut: `{"PID.3":"X"}` + "\n"},
		{name: "no match", args: []string{"ZZZ-1", "--json"}, fixture: "vxu_v04.hl7", wantOut: "{}\n", wantExit: ExitNoMatch},
		{name: "match with empty value exits 0", args: []string{"PID-5.3", "--json"}, stdin: "MSH|^~\\&|A\rPID|1||X||SMITH^JOHN^", wantOut: "{}\n"},
		{name: "wildcard single occurrence", args: []string{"OBX[*]-3.1", "--json"}, stdin: one, wantOut: `{"OBX.3.1":"X"}` + "\n"},
		{name: "explicit index single occurrence", args: []string{"OBX[1]-3.1", "--json"}, stdin: one, wantOut: `{"OBX.3.1":"X"}` + "\n"},
		{name: "plain single occurrence", args: []string{"OBX-3.1", "--json"}, stdin: one, wantOut: `{"OBX.3.1":"X"}` + "\n"},
		{name: "wildcard two occurrences", args: []string{"OBX[*]-3.1", "--json"}, stdin: two, wantOut: `{"OBX[1].3.1":"X","OBX[2].3.1":"Z"}` + "\n"},
		{name: "batch array", args: []string{"--json"}, fixture: "batch.hl7", wantOutHas: []string{`[{"MSH.1"`, `"PID.5.1":"ZTEST"`, `},{"MSH.1"`, `"PID.7":"20180808678923411"`, "}]\n"}},
		{name: "batch ndjson", args: []string{"--json", "--ndjson"}, fixture: "batch.hl7", wantOutHas: []string{"\"PID.5.1\":\"ZTEST\",\"PID.5.2\":\"PEDIARIX\"", "}\n{\"MSH.1\"", "\"PID.7\":\"20180808678923411\""}},
		{name: "single ndjson is one line", args: []string{"PID-5.1", "--json", "--ndjson"}, fixture: "vxu_v04.hl7", wantOut: `{"PID.5.1":"Snow"}` + "\n"},
		{name: "batch partial match", args: []string{"PID-5.1", "--json"}, stdin: two + "\rMSH|^~\\&|A\rPID|1||X||SMITH^J", wantOut: `[{},{"PID.5.1":"SMITH"}]` + "\n"},
		{name: "batch no match", args: []string{"ZZZ-1", "--json"}, fixture: "batch.hl7", wantOut: "[]\n", wantExit: ExitNoMatch},
		{name: "batch ndjson no match", args: []string{"ZZZ-1", "--json", "--ndjson"}, fixture: "batch.hl7", wantOut: "", wantExit: ExitNoMatch},
		{name: "envelopes only", args: []string{"--json"}, stdin: "FHS|^~\\&|A\rFTS|1", wantOut: "[]\n", wantExit: ExitNoMatch},
		{name: "empty input", args: []string{"--json"}, stdin: "", wantOut: "{}\n", wantErrHas: []string{"emptyInput"}},
		{name: "empty input strict", args: []string{"--json", "--strict"}, stdin: "", wantOut: "{}\n", wantExit: ExitStrict},
		{name: "no MSH", args: []string{"--json"}, stdin: "PID|1||X", wantOut: `{"PID.1":"1","PID.3":"X"}` + "\n", wantErrHas: []string{"missingHeaderSegment"}},
		{name: "short MSH-2 keeps tilde as data", args: []string{"PID-3", "--json"}, stdin: "MSH|^|A\rPID|1||a~b", wantOut: `{"PID.3":"a~b"}` + "\n"},
		{name: "garbage is valid json", args: []string{"--json"}, fixture: "garbage.hl7", wantOutHas: []string{"{"}},
		{name: "garbage strict", args: []string{"--json", "--strict"}, fixture: "garbage.hl7", wantOutHas: []string{"{"}, wantExit: ExitStrict},
	})
	var out bytes.Buffer
	Run([]string{"--json"}, strings.NewReader("MSH|^~\\&|A\rPID|1||\xff\xfe"), &out, io.Discard, Options{})
	var decoded map[string]string
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || !strings.Contains(decoded["PID.3"], "\uFFFD") {
		t.Errorf("invalid UTF-8 leaf produced %q", out.String())
	}
	out.Reset()
	Run([]string{"--json"}, bytes.NewReader(fixture(t, "garbage.hl7")), &out, io.Discard, Options{})
	if !json.Valid(out.Bytes()) {
		t.Errorf("garbage produced invalid JSON %q", out.String())
	}
}

// TestViewerDispatch covers the TUI branch: the viewer opens only for a
// terminal with input, and gets exactly what was loaded.
func TestViewerDispatch(t *testing.T) {
	vxu := fixturePath("vxu_v04.hl7")
	batch := fixturePath("batch.hl7")
	tests := []struct {
		name          string
		args          []string
		stdin         string
		stdinTerminal bool
		stdoutTerm    bool
		noViewer      bool
		wantCalled    bool
		wantMessages  int
		wantFilename  string
		wantVersion   string
		wantExit      int
	}{
		{name: "file in a terminal", args: []string{"-f", vxu}, stdinTerminal: true, stdoutTerm: true, wantCalled: true, wantMessages: 1, wantFilename: vxu},
		{name: "piped stdin in a terminal", stdin: string(fixture(t, "vxu_v04.hl7")), stdoutTerm: true, wantCalled: true, wantMessages: 1, wantFilename: ""},
		{name: "-f - is stdin", args: []string{"-f", "-"}, stdin: string(fixture(t, "vxu_v04.hl7")), stdoutTerm: true, wantCalled: true, wantMessages: 1, wantFilename: ""},
		{name: "batch passes every message", args: []string{"-f", batch}, stdinTerminal: true, stdoutTerm: true, wantCalled: true, wantMessages: 5, wantFilename: batch},
		{name: "empty input opens an empty message", stdin: "", stdoutTerm: true, wantCalled: true, wantMessages: 1},
		{name: "override is passed through", args: []string{"-f", vxu, "--hl7-version", "2.3"}, stdinTerminal: true, stdoutTerm: true, wantCalled: true, wantMessages: 1, wantFilename: vxu, wantVersion: "2.3"},
		{name: "strict has no extra effect in TUI mode", args: []string{"-f", vxu, "--strict"}, stdinTerminal: true, stdoutTerm: true, wantCalled: true, wantMessages: 1, wantFilename: vxu},
		{name: "bare invocation", stdinTerminal: true, stdoutTerm: true, wantExit: ExitUsage},
		{name: "bad override never opens", args: []string{"-f", vxu, "--hl7-version", "2.9"}, stdinTerminal: true, stdoutTerm: true, wantExit: ExitUsage},
		{name: "--json in a terminal never opens", args: []string{"--json", "-f", vxu}, stdinTerminal: true, stdoutTerm: true, wantExit: ExitOK},
		{name: "path in a terminal never opens", args: []string{"PID-5.1", "-f", vxu}, stdinTerminal: true, stdoutTerm: true, wantExit: ExitOK},
		{name: "piped stdout never opens", args: []string{"-f", vxu}, stdinTerminal: true, stdoutTerm: false, wantExit: ExitUsage},
		{name: "no viewer built", args: []string{"-f", vxu}, stdinTerminal: true, stdoutTerm: true, noViewer: true, wantExit: ExitUsage},
		{name: "unreadable file", args: []string{"-f", "/nonexistent/x.hl7"}, stdinTerminal: true, stdoutTerm: true, wantExit: ExitUsage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got *ViewerInput
			opts := Options{StdoutIsTerminal: tc.stdoutTerm, StdinIsTerminal: tc.stdinTerminal}
			if !tc.noViewer {
				opts.OpenViewer = func(in ViewerInput) int { got = &in; return 0 }
			}
			var stdout, stderr bytes.Buffer
			exit := Run(tc.args, strings.NewReader(tc.stdin), &stdout, &stderr, opts)
			if exit != tc.wantExit {
				t.Errorf("exit = %d, want %d; stderr %q", exit, tc.wantExit, stderr.String())
			}
			if (got != nil) != tc.wantCalled {
				t.Fatalf("viewer called = %v, want %v", got != nil, tc.wantCalled)
			}
			if got == nil {
				return
			}
			if len(got.Messages) != tc.wantMessages {
				t.Errorf("messages = %d, want %d", len(got.Messages), tc.wantMessages)
			}
			for _, m := range got.Messages {
				if len(m.Segments) > 0 && m.SegmentID(m.Segments[0]) != "MSH" {
					t.Errorf("first segment %q, want MSH (envelopes must be stripped)", m.SegmentID(m.Segments[0]))
				}
			}
			if got.Filename != tc.wantFilename {
				t.Errorf("filename = %q, want %q", got.Filename, tc.wantFilename)
			}
			if got.HL7Version != tc.wantVersion {
				t.Errorf("hl7 version = %q, want %q", got.HL7Version, tc.wantVersion)
			}
		})
	}
}
