package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
)

func corpusPath(name string) string {
	return filepath.Join("..", "..", "testdata", "corpus", name)
}

func corpusFiles(t *testing.T) []string {
	t.Helper()
	names, err := filepath.Glob(corpusPath("*.hl7"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no corpus files: %v", err)
	}
	return names
}

func mllpFiles(t *testing.T) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join("..", "..", "testdata", "mllp", "*.mllp"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no mllp files: %v", err)
	}
	return names
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// parseFixture parses a corpus file as the CLI would: through intake, first
// message item.
func parseFixture(t *testing.T, name string) *hl7.Message {
	t.Helper()
	return firstMessage(t, readFile(t, corpusPath(name)))
}

func firstMessage(t *testing.T, src []byte) *hl7.Message {
	t.Helper()
	for _, item := range hl7.Ingest(src) {
		if item.Kind == hl7.ItemMessage {
			return item.Message
		}
	}
	return hl7.Parse(nil)
}

// parseInline parses a message written with \r as the segment separator.
func parseInline(s string) *hl7.Message {
	return hl7.Parse([]byte(strings.ReplaceAll(s, "\n", "\r")))
}

func dict(t *testing.T, version string) *spec.Dictionary {
	t.Helper()
	d, err := spec.Load(version)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const header = "MSH|^~\\&|A|B|C|D|20240101||ADT^A01|1|P|2.5.1\n"

// paths renders every visible row's path.
func paths(s *treeState) []string {
	out := make([]string, len(s.rows))
	for i, r := range s.rows {
		out[i] = s.tree.pathString(r.node)
	}
	return out
}

func newState(t *testing.T, msg *hl7.Message, showEmpty bool) *treeState {
	t.Helper()
	tr := buildTree(msg, dict(t, "2.5.1"), showEmpty)
	s := &treeState{tree: tr, expanded: tr.initialExpansion(), showEmpty: showEmpty}
	s.refresh()
	return s
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// zHeavy is a message made mostly of locally defined Z-segments: components,
// subcomponents, repetitions, a long field run, and a segment with no fields.
const zHeavy = "MSH|^~\\&|A|B|||20240101||ADT^A08|Z1|P|2.3\r" +
	"PID|1||X\r" +
	"ZB1|1|BILLING^SPECIAL|42&SUB1&SUB2^COMP2|Y\r" +
	"ZB2|9|~REP1~REP2~REP3|TRAILING~\r" +
	"ZPI|COVERAGE^FULL|OWNER^PRIMARY&BACKUP|X\r" +
	"ZZZ|a1|b2|c3|d4|e5|f6|g7|h8|i9|j10|k11|l12|m13|n14|o15|p16|q17|r18|s19|t20\r" +
	"ZXX|"
