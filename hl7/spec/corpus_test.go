package spec

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
)

// corpusDir is the shared fixture corpus at the repository root.
const corpusDir = "../../testdata/corpus"

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(corpusDir, name))
	if err != nil {
		t.Fatalf("reading fixture %s: %v", name, err)
	}
	return data
}

// corpusExpectations records, per fixture, the version its MSH-12 declares.
// The fixture is the specification: when one disagrees with this table, the
// table is what changes.
var corpusExpectations = map[string]struct {
	version  string
	fallback bool
}{
	"adt_a01.hl7":            {"2.3", false},
	"batch.hl7":              {"2.4", false}, // the first MSH inside the batch
	"crlf_endings.hl7":       {"2.5.1", false},
	"garbage.hl7":            {"2.5.1", true},
	"mdm_t02.hl7":            {"2.3", false},
	"nonstandard_delims.hl7": {"2.5.1", false},
	"oru_r01.hl7":            {"2.5", false},
	"oru_r01_v24.hl7":        {"2.4", false},
	"rsp_k11.hl7":            {"2.5.1", false},
	"truncated.hl7":          {"2.4", false},
	"vxu_v04.hl7":            {"2.5.1", false},
}

func TestForMessageOverCorpus(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join(corpusDir, "*.hl7"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != len(corpusExpectations) {
		t.Errorf("corpus has %d fixtures but the expectation table has %d; every fixture needs an entry", len(paths), len(corpusExpectations))
	}
	for _, path := range paths {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			want, ok := corpusExpectations[name]
			if !ok {
				t.Fatalf("no expectation recorded for %s", name)
			}
			msg := hl7.Parse(readFixture(t, name))
			dict, det := ForMessage(msg)
			if dict == nil {
				t.Fatal("nil dictionary")
			}
			if det.Version != want.version || dict.Version != want.version {
				t.Errorf("version = %s (dictionary %s), want %s; declared %q", det.Version, dict.Version, want.version, det.Declared)
			}
			if det.Fallback != want.fallback {
				t.Errorf("Fallback = %v, want %v", det.Fallback, want.fallback)
			}
			if string(msg.Serialize()) != string(readFixture(t, name)) {
				t.Error("detection must leave the round-trip byte-identical")
			}
		})
	}
}

// pathologicalInputs mirrors the hl7 package's never-fail table (it lives in
// that package's tests, so it is repeated here) plus its binary case. Every
// one must detect without panicking and fall back to 2.5.1, except the
// header that declares a version.
func TestForMessageOverPathologicalInputs(t *testing.T) {
	tests := []struct {
		name     string
		input    []byte
		version  string
		fallback bool
	}{
		{"empty", []byte(""), "2.5.1", true},
		{"space", []byte(" "), "2.5.1", true},
		{"terminators only", []byte("\r\r\r\n\n"), "2.5.1", true},
		{"identifier only", []byte("MSH"), "2.5.1", true},
		{"field separator only", []byte("MSH|"), "2.5.1", true},
		{"one encoding character", []byte("MSH|^"), "2.5.1", true},
		{"header only", []byte("MSH|^~\\&"), "2.5.1", true},
		{"separators without identifier", []byte("|||||"), "2.5.1", true},
		{"encoding characters alone", []byte("^~\\&"), "2.5.1", true},
		{"header plus bare segment", []byte("MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID"), "2.5.1", false},
		{"one weird line", []byte("ONLY ONE WEIRD LINE WITH NO DELIMITERS AT ALL"), "2.5.1", true},
		{"binary garbage", []byte{0x00, 0xFF, 0xFE, 0x0B, 'h', 'a', 'l', 'f', ' ', 'a', 0x0D, 0x80, 0x81}, "2.5.1", true},
		{"mllp framed", []byte("\x0bMSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||X\r\x1c\r"), "2.5.1", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := hl7.Parse(tc.input)
			dict, det := ForMessage(msg)
			if dict == nil {
				t.Fatal("nil dictionary")
			}
			if det.Version != tc.version || det.Fallback != tc.fallback {
				t.Errorf("Detection = %+v, want version %s fallback %v", det, tc.version, tc.fallback)
			}
			if _, err := DetectVersionWithOverride(msg, "2.3"); err != nil {
				t.Errorf("override on pathological input: %v", err)
			}
		})
	}
}

// knownBeyondSpec lists populated fields in fixtures that the declared
// version's dictionary does not define. The fixture is the specification and
// is not edited to fit the dictionary; instead the exception is recorded.
var knownBeyondSpec = map[string]map[string]bool{
	// MSH-22 (Sending Responsible Organization) was added in HL7 2.7; this
	// 2.5.1 message carries it anyway, as real-world IIS traffic does.
	"vxu_v04.hl7": {"MSH-22": true},
}

// TestDescribeOverFixture walks every segment and populated field of a
// fixture and asserts the base dictionary describes each field of every
// non-Z segment, except the recorded knownBeyondSpec fields. Z-segments are
// reported, not failed: the base layer does not know them by design.
func TestDescribeOverFixture(t *testing.T) {
	inputs := map[string][]byte{"vxu_v04.hl7": readFixture(t, "vxu_v04.hl7"), "z-heavy": []byte(zHeavy)}
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			exceptions := knownBeyondSpec[name]
			msg := hl7.Parse(input)
			dict, det := ForMessage(msg)
			if det.Fallback {
				t.Fatalf("%s should declare a shipped version, got %+v", name, det)
			}
			zSeen := map[string]bool{}
			described := 0
			for _, seg := range msg.Segments {
				id := msg.SegmentID(seg)
				if strings.HasPrefix(id, "Z") {
					zSeen[id] = true
					continue
				}
				if _, ok := dict.Segment(id); !ok {
					t.Errorf("segment %s is not in the %s dictionary", id, dict.Version)
					continue
				}
				for _, field := range seg.Fields {
					if field.Span.IsEmpty() {
						continue
					}
					if _, ok := dict.Describe(id, field.Number); !ok {
						key := id + "-" + strconv.Itoa(field.Number)
						if exceptions[key] {
							t.Logf("%s: %s is populated but not defined in %s (scenario: message carries a field beyond its version's definition)", name, key, dict.Version)
							continue
						}
						t.Errorf("Describe(%q, %d) failed for a populated field", id, field.Number)
						continue
					}
					described++
				}
			}
			if described == 0 {
				t.Error("no fields were described; the walk found nothing")
			}
			var zs []string
			for id := range zSeen {
				if !strings.HasPrefix(id, "Z") {
					t.Errorf("reported %q as a Z-segment", id)
				}
				zs = append(zs, id)
			}
			sort.Strings(zs)
			t.Logf("%s: described %d populated fields; Z-segments found: %v", name, described, zs)
		})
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
