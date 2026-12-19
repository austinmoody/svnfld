package hl7

import (
	"os"
	"path/filepath"
	"testing"
)

// corpusDir is the shared fixture corpus, kept at the repository root per
// the project brief §3 rather than beside the package.
const corpusDir = "../testdata/corpus"

// corpusFile is one fixture: its base name and its bytes exactly as they sit
// on disk.
type corpusFile struct {
	Name  string
	Bytes []byte
}

// loadCorpus reads every *.hl7 file in the corpus as raw bytes. Nothing is
// translated — line endings, invalid UTF-8, and framing bytes all arrive as
// written, because the fixtures are the specification.
func loadCorpus(t testing.TB) []corpusFile {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(corpusDir, "*.hl7"))
	if err != nil {
		t.Fatalf("globbing corpus: %v", err)
	}
	files := make([]corpusFile, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		files = append(files, corpusFile{Name: filepath.Base(path), Bytes: data})
	}
	return files
}

// corpusFixture returns the named fixture's bytes, failing if it is absent.
func corpusFixture(t testing.TB, name string) []byte {
	t.Helper()
	for _, file := range loadCorpus(t) {
		if file.Name == name {
			return file.Bytes
		}
	}
	t.Fatalf("fixture %s not found in %s", name, corpusDir)
	return nil
}

func TestCorpusIsPresent(t *testing.T) {
	files := loadCorpus(t)
	if len(files) < 11 {
		t.Fatalf("corpus has %d files, want at least 11", len(files))
	}
	for _, file := range files {
		if len(file.Bytes) == 0 {
			t.Errorf("%s is empty", file.Name)
		}
	}
}

// pathologicalInputs are the inline never-fail cases ported from the earlier prototype's
// CorpusTests: empty, whitespace, bare terminators, truncated headers,
// delimiters with no content, and lines that are not HL7 at all.
var pathologicalInputs = []struct {
	Name  string
	Input string
}{
	{"empty", ""},
	{"space", " "},
	{"terminators only", "\r\r\r\n\n"},
	{"identifier only", "MSH"},
	{"field separator only", "MSH|"},
	{"one encoding character", "MSH|^"},
	{"header only", "MSH|^~\\&"},
	{"separators without identifier", "|||||"},
	{"encoding characters alone", "^~\\&"},
	{"header plus bare segment", "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID"},
	{"one weird line", "ONLY ONE WEIRD LINE WITH NO DELIMITERS AT ALL"},
}

// mllpFramed is a message still wearing its MLLP framing. Parse does not
// normalize, so it must keep the framing bytes and round-trip them; only
// Ingest strips them.
var mllpFramed = []byte("\x0bMSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||X\r\x1c\r")

// binaryGarbage is the earlier prototype's separate binary case: NUL, invalid UTF-8, an MLLP
// start byte, and a lone CR mid-content. It rides alongside the table above
// rather than in it, since the table is strings.
var binaryGarbage = func() []byte {
	out := []byte{0x00, 0xFF, 0xFE, 0x0B}
	out = append(out, "half a segment"...)
	return append(out, 0x0D, 0x80, 0x81)
}()

func TestPathologicalTableIsComplete(t *testing.T) {
	if len(pathologicalInputs) != 11 {
		t.Fatalf("pathological table has %d entries, want 11", len(pathologicalInputs))
	}
	seen := map[string]bool{}
	for _, tc := range pathologicalInputs {
		if seen[tc.Input] {
			t.Errorf("duplicate pathological input %q", tc.Input)
		}
		seen[tc.Input] = true
	}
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
