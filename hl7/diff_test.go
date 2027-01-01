package hl7

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// BenchmarkDiff self-diffs and cross-diffs messages with many fields and many
// changed segments, the shapes that dominate diff cost. Run with:
//
//	go test ./hl7 -run '^$' -bench Diff -benchmem
func BenchmarkDiff(b *testing.B) {
	const fields = 40000
	const segments = 2000
	build := func(change bool) []byte {
		var sb strings.Builder
		sb.WriteString("MSH|^~\\&|A\rZZZ|")
		for i := 0; i < fields; i++ {
			if i > 0 {
				sb.WriteByte('|')
			}
			sb.WriteString("f")
		}
		sb.WriteByte('\r')
		for i := 0; i < segments; i++ {
			sb.WriteString("OBX|1|")
			if change && i%2 == 0 {
				sb.WriteString("CHANGED")
			} else {
				sb.WriteString("same")
			}
			sb.WriteByte('\r')
		}
		return []byte(sb.String())
	}
	same := Parse(build(false))
	other := Parse(build(true))
	b.Run("SelfManyFields", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = Diff(same, same)
		}
	})
	b.Run("ChangedSegments", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = Diff(same, other)
		}
	})
}

// diffDir is the diff subcommand's fixture directory, kept beside the corpus
// but outside its glob, so reading it is a test of its own.
const diffDir = "../testdata/diff"

// diffMSH is a minimal header every inline diff fixture starts with.
const diffMSH = "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\r"

// mustPath parses a path or fails the test.
func mustPath(t testing.TB, s string) Path {
	t.Helper()
	p, err := ParsePath(s)
	if err != nil {
		t.Fatalf("ParsePath(%q): %v", s, err)
	}
	return p
}

// diffCase is one row of a Diff/DiffAt table.
type diffCase struct {
	name string
	a, b string
	at   string // when set, DiffAt is run with this path instead of Diff
	want []Change
}

// runDiffTable runs Diff (or DiffAt when at is set) over the table.
func runDiffTable(t *testing.T, cases []diffCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, b := Parse([]byte(tc.a)), Parse([]byte(tc.b))
			var got []Change
			if tc.at != "" {
				got = DiffAt(a, b, mustPath(t, tc.at))
			} else {
				got = Diff(a, b)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("diff =\n%s\nwant:\n%s", formatChanges(got), formatChanges(tc.want))
			}
		})
	}
}

// formatChanges renders changes one per line for test failures.
func formatChanges(changes []Change) string {
	if len(changes) == 0 {
		return "  (empty)\n"
	}
	var b strings.Builder
	for _, c := range changes {
		b.WriteString("  {Path: " + c.Path.String() + ", Kind: " + string(c.Kind) +
			", Old: " + c.Old + ", New: " + c.New + "}\n")
	}
	return b.String()
}

func TestDiff(t *testing.T) {
	runDiffTable(t, []diffCase{
		{
			name: "value change at leaf path",
			a:    diffMSH + "PID|1||X||EVE^A^L||19700101|M\r",
			b:    diffMSH + "PID|1||X||ADAM^A^L||19700101|M\r",
			want: []Change{{Path: Path{Segment: "PID", Field: 5, Component: 1}, Kind: ChangeChanged, Old: "EVE", New: "ADAM"}},
		},
		{
			name: "added segment carries raw text",
			a:    diffMSH + "PID|1\rNK1|1|X\r",
			b:    diffMSH + "PID|1\rNK1|1|X\rNK1|2|Y\r",
			want: []Change{{Path: Path{Segment: "NK1", SegmentOccurrence: 2}, Kind: ChangeAdded, New: "NK1|2|Y"}},
		},
		{
			name: "removed field",
			a:    diffMSH + "PID|1||X||E|||M\r",
			b:    diffMSH + "PID|1||X||E||\r",
			want: []Change{{Path: Path{Segment: "PID", Field: 8}, Kind: ChangeRemoved, Old: "M"}},
		},
		{
			name: "moved segment reported once",
			a:    diffMSH + "OBR|1\rOBX|1|A\rOBX|2|B\rOBR|2\r",
			b:    diffMSH + "OBR|1\rOBX|1|A\rOBR|2\rOBX|2|B\r",
			want: []Change{{Path: Path{Segment: "OBX", SegmentOccurrence: 2}, Kind: ChangeMoved, Old: "OBX|2|B", New: "OBX|2|B"}},
		},
		{
			name: "repetition count change",
			a:    diffMSH + "PID|1||A~B\r",
			b:    diffMSH + "PID|1||A~B~C\r",
			want: []Change{{Path: Path{Segment: "PID", Field: 3, Repetition: 3}, Kind: ChangeAdded, New: "C"}},
		},
		{
			name: "subcomponent change",
			a:    diffMSH + "PID|1||X||A^B&C\r",
			b:    diffMSH + "PID|1||X||A^B&D\r",
			want: []Change{{Path: Path{Segment: "PID", Field: 5, Component: 2, Subcomponent: 2}, Kind: ChangeChanged, Old: "C", New: "D"}},
		},
		{
			name: "segment occurrence shown when either side shows it",
			a:    diffMSH + "NK1|X\r",
			b:    diffMSH + "NK1|Y\rNK1|2|Z\r",
			want: []Change{
				{Path: Path{Segment: "NK1", SegmentOccurrence: 1, Field: 1}, Kind: ChangeChanged, Old: "X", New: "Y"},
				{Path: Path{Segment: "NK1", SegmentOccurrence: 2}, Kind: ChangeAdded, New: "NK1|2|Z"},
			},
		},
		{
			name: "nonstandard delimiters change only MSH-1 and MSH-2",
			a:    "MSH|^~\\&|A|B\rPID|1||X\r",
			b:    "MSH#*+!%#A#B\rPID#1##X\r",
			want: []Change{
				{Path: Path{Segment: "MSH", Field: 1}, Kind: ChangeChanged, Old: "|", New: "#"},
				{Path: Path{Segment: "MSH", Field: 2}, Kind: ChangeChanged, Old: `^~\&`, New: "*+!%"},
			},
		},
		{
			name: "short MSH-2 still diffs values",
			a:    "MSH|^~|A\rPID|1||X\r",
			b:    "MSH|^~|A\rPID|1||Y\r",
			want: []Change{{Path: Path{Segment: "PID", Field: 3}, Kind: ChangeChanged, Old: "X", New: "Y"}},
		},
		{
			name: "escape-encoding-only difference produces no change",
			a:    diffMSH + `PID|1||X||\X41\BC` + "\r",
			b:    diffMSH + "PID|1||X||ABC\r",
			want: nil,
		},
		{
			name: "empty field differs from absent field",
			a:    diffMSH + "PID|1||X\r",
			b:    diffMSH + "PID|1||X|\r",
			want: []Change{{Path: Path{Segment: "PID", Field: 4}, Kind: ChangeAdded, New: ""}},
		},
		{
			name: "identical messages produce no changes",
			a:    diffMSH + "PID|1||X||EVE^A\r",
			b:    diffMSH + "PID|1||X||EVE^A\r",
			want: nil,
		},
		{
			name: "both empty",
			a:    "",
			b:    "",
			want: nil,
		},
		{
			name: "binary garbage against itself",
			a:    string(binaryGarbage),
			b:    string(binaryGarbage),
			want: nil,
		},
	})
}

func TestDiffAt(t *testing.T) {
	runDiffTable(t, []diffCase{
		{
			name: "subtree restriction reports only the path's changes",
			a:    diffMSH + "PID|1||X||EVE^L\rOBX|1|NM|A||1\rOBX|2|NM|B||2\r",
			b:    diffMSH + "PID|1||X||ADAM^L\rOBX|1|NM|A||1\rOBX|2|NM|B||3\r",
			at:   "OBX[*]-5",
			want: []Change{{Path: Path{Segment: "OBX", SegmentOccurrence: 2, Field: 5}, Kind: ChangeChanged, Old: "2", New: "3"}},
		},
		{
			name: "added segment under the path reported at its own path",
			a:    diffMSH + "OBX|1|NM|A||1\rOBX|2|NM|B||2\r",
			b:    diffMSH + "OBX|1|NM|A||1\rOBX|2|NM|B||2\rOBX|3|NM|C||3\r",
			at:   "OBX[*]-5",
			want: []Change{{Path: Path{Segment: "OBX", SegmentOccurrence: 3, Field: 5}, Kind: ChangeAdded, New: "3"}},
		},
		{
			name: "element resolving in only one input",
			a:    diffMSH + "PID|1\r",
			b:    diffMSH + "PID|1\rNTE|1||ADDED\r",
			at:   "NTE-3",
			want: []Change{{Path: Path{Segment: "NTE", Field: 3}, Kind: ChangeAdded, New: "ADDED"}},
		},
		{
			name: "whole-segment path compares segment subtrees",
			a:    diffMSH + "OBX|1|A\rOBX|2|B\r",
			b:    diffMSH + "OBX|1|A\rOBX|2|C\r",
			at:   "OBX[*]",
			want: []Change{{Path: Path{Segment: "OBX", SegmentOccurrence: 2, Field: 2}, Kind: ChangeChanged, Old: "B", New: "C"}},
		},
		{
			name: "path matching nothing yields no changes",
			a:    diffMSH + "PID|1\r",
			b:    diffMSH + "PID|2\r",
			at:   "ZZZ-1",
			want: nil,
		},
		{
			name: "wildcard path pairs by occurrence, not list index",
			a:    diffMSH + "OBX|1||X\rOBX|2\r",
			b:    diffMSH + "OBX|1\rOBX|2||X\r",
			at:   "OBX[*]-3",
			want: []Change{
				{Path: Path{Segment: "OBX", SegmentOccurrence: 1, Field: 3}, Kind: ChangeRemoved, Old: "X"},
				{Path: Path{Segment: "OBX", SegmentOccurrence: 2, Field: 3}, Kind: ChangeAdded, New: "X"},
			},
		},
		{
			name: "wildcard repetition pairs by occurrence and repetition",
			a:    diffMSH + "OBX|1||A~B\rOBX|2||C\r",
			b:    diffMSH + "OBX|1||A\rOBX|2||C\r",
			at:   "OBX[*]-3(*)",
			want: []Change{{Path: Path{Segment: "OBX", SegmentOccurrence: 1, Field: 3, Repetition: 2}, Kind: ChangeRemoved, Old: "B"}},
		},
		{
			name: "middle occurrence lacking the field does not shift pairing",
			a:    diffMSH + "OBX|1||X\rOBX|2\r",
			b:    diffMSH + "OBX|1\rOBX|2||Z\r",
			at:   "OBX[*]-3",
			want: []Change{
				{Path: Path{Segment: "OBX", SegmentOccurrence: 1, Field: 3}, Kind: ChangeRemoved, Old: "X"},
				{Path: Path{Segment: "OBX", SegmentOccurrence: 2, Field: 3}, Kind: ChangeAdded, New: "Z"},
			},
		},
		{
			name: "middle of three occurrences lacking the field",
			a:    diffMSH + "OBX|1||X\rOBX|2\rOBX|3||Z\r",
			b:    diffMSH + "OBX|1||X\rOBX|2||Y\rOBX|3||Z\r",
			at:   "OBX[*]-3",
			want: []Change{{Path: Path{Segment: "OBX", SegmentOccurrence: 2, Field: 3}, Kind: ChangeAdded, New: "Y"}},
		},
		{
			name: "wildcard repetition with component",
			a:    diffMSH + "PID|1||A^1~B^2\r",
			b:    diffMSH + "PID|1||A^1~C^9\r",
			at:   "PID-3(*).2",
			want: []Change{{Path: Path{Segment: "PID", Field: 3, Repetition: 2, Component: 2}, Kind: ChangeChanged, Old: "2", New: "9"}},
		},
	})
}

// TestDiffNeverMutatesAndSelfDiffsAcrossFixtures runs the purity and self-diff
// invariants over every corpus file and — via its own glob, since
// testdata/diff/ sits outside the corpus glob — every diff fixture.
func TestDiffNeverMutatesAndSelfDiffsAcrossFixtures(t *testing.T) {
	var files []corpusFile
	files = append(files, loadCorpus(t)...)
	paths, err := filepath.Glob(filepath.Join(diffDir, "*.hl7"))
	if err != nil {
		t.Fatalf("globbing %s: %v", diffDir, err)
	}
	if len(paths) == 0 {
		t.Fatalf("no *.hl7 files under %s: the dedicated diff-fixture read found nothing", diffDir)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		files = append(files, corpusFile{Name: path, Bytes: data})
	}

	for _, f := range files {
		m := Parse(f.Bytes)
		before := string(m.Serialize())
		if got := Diff(m, m); len(got) != 0 {
			t.Errorf("%s: Diff(m, m) = %v, want empty", f.Name, got)
		}
		for _, g := range files {
			other := Parse(g.Bytes)
			checkChangePaths(t, m, other, Diff(m, other))
			_ = DiffAt(m, other, mustPath(t, "PID-5.1"))
		}
		if after := string(m.Serialize()); after != before {
			t.Errorf("%s: Serialize changed after diffing: %q -> %q", f.Name, before, after)
		}
	}
}

// checkChangePaths asserts the path property of a diff result: every change's
// path resolves to exactly one element in each message that holds the node —
// b for added/changed/moved, a for removed/changed/moved — and that element's
// text equals the change's New (b side) or Old (a side), raw source for
// segments and escape-decoded value below.
func checkChangePaths(t testing.TB, a, b *Message, changes []Change) {
	t.Helper()
	text := func(m *Message, c Change) (string, bool) {
		matches := m.Resolve(c.Path)
		if len(matches) != 1 {
			return "", false
		}
		if c.Path.Field == 0 {
			return string(m.Raw(matches[0].Span)), true
		}
		return m.Value(matches[0].Span), true
	}
	for _, c := range changes {
		if c.Kind != ChangeRemoved {
			got, ok := text(b, c)
			if !ok || got != c.New {
				t.Errorf("change %v (%s): resolves in b to %q (ok=%v), want New %q", c.Path, c.Kind, got, ok, c.New)
			}
		}
		if c.Kind != ChangeAdded {
			got, ok := text(a, c)
			if !ok || got != c.Old {
				t.Errorf("change %v (%s): resolves in a to %q (ok=%v), want Old %q", c.Path, c.Kind, got, ok, c.Old)
			}
		}
	}
}

// TestDiffPathologicalInputs does not panic on any input, including binary
// garbage against empty input.
func TestDiffPathologicalInputs(t *testing.T) {
	inputs := append([]corpusFile{}, loadCorpus(t)...)
	for _, tc := range pathologicalInputs {
		inputs = append(inputs, corpusFile{Name: tc.Name, Bytes: []byte(tc.Input)})
	}
	inputs = append(inputs, corpusFile{Name: "binaryGarbage", Bytes: binaryGarbage})
	for _, a := range inputs {
		for _, b := range inputs {
			ma, mb := Parse(a.Bytes), Parse(b.Bytes)
			_ = Diff(ma, mb)
			_ = DiffAt(ma, mb, mustPath(t, "MSH-2"))
			_ = DiffAt(ma, mb, mustPath(t, "PID[*]-3(*)"))
		}
	}
}

// FuzzDiff checks that diffing any two inputs never panics, never mutates
// either message, and always self-diffs to empty.
func FuzzDiff(f *testing.F) {
	for _, file := range loadCorpus(f) {
		f.Add(file.Bytes, file.Bytes)
	}
	paths, err := filepath.Glob(filepath.Join(diffDir, "*.hl7"))
	if err != nil {
		f.Fatalf("globbing %s: %v", diffDir, err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			f.Fatalf("reading %s: %v", path, err)
		}
		f.Add(data, data)
	}
	f.Add([]byte(diffMSH+"PID|1||X||EVE^A\r"), []byte(diffMSH+"PID|1||X||ADAM^A\r"))
	f.Add([]byte(""), []byte(""))
	f.Add(binaryGarbage, []byte("MSH|^~\\&|A\r"))
	f.Fuzz(func(t *testing.T, aBytes, bBytes []byte) {
		a, b := Parse(aBytes), Parse(bBytes)
		beforeA, beforeB := string(a.Serialize()), string(b.Serialize())
		changes := Diff(a, b)
		checkChangePaths(t, a, b, changes)
		for _, s := range []string{"MSH-2", "PID-5.1", "OBX[*]-3", "ZZZ-1", "PID"} {
			p, err := ParsePath(s)
			if err != nil {
				t.Fatalf("ParsePath(%q): %v", s, err)
			}
			_ = DiffAt(a, b, p)
		}
		if got := Diff(a, a); len(got) != 0 {
			t.Fatalf("Diff(m, m) = %v, want empty", got)
		}
		if string(a.Serialize()) != beforeA || string(b.Serialize()) != beforeB {
			t.Fatal("Diff mutated its input")
		}
	})
}
