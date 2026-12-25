package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
)

func TestKeyCollapseRules(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string // keys in order, restricted to non-MSH segments
	}{
		{"single occurrence and repetition", "MSH|^~\\&|A\rPID|1||X^Y", []string{"PID.1", "PID.3.1", "PID.3.2"}},
		{"multiple occurrences", "MSH|^~\\&|A\rOBX|1|ST|X^Y\rOBX|2|ST|Z^W", []string{"OBX[1].1", "OBX[1].2", "OBX[1].3.1", "OBX[1].3.2", "OBX[2].1", "OBX[2].2", "OBX[2].3.1", "OBX[2].3.2"}},
		{"repetitions", "MSH|^~\\&|A\rPID|1||a^b~c", []string{"PID.1", "PID.3[1].1", "PID.3[1].2", "PID.3[2]"}},
		{"unsplit field", "MSH|^~\\&|A\rPID|1|||||||M", []string{"PID.1", "PID.8"}},
		{"subcomponents", "MSH|^~\\&|A\rZZZ|A&B", []string{"ZZZ.1.1.1", "ZZZ.1.1.2"}},
		{"subcomponent inside split component", "MSH|^~\\&|A\rZZZ|X^A&B", []string{"ZZZ.1.1", "ZZZ.1.2.1", "ZZZ.1.2.2"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := hl7.Parse([]byte(tc.input))
			var got []string
			for _, leaf := range m.Leaves() {
				if m.SegmentID(m.Segments[leaf.Segment-1]) == "MSH" || leaf.Span.Start == leaf.Span.End {
					continue
				}
				got = append(got, Key(leaf))
			}
			if len(got) != len(tc.want) {
				t.Fatalf("keys = %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("key %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
	m := hl7.Parse([]byte("MSH|^~\\&|A|B"))
	leaves := m.Leaves()
	if Key(leaves[0]) != "MSH.1" || Key(leaves[1]) != "MSH.2" {
		t.Errorf("header keys = %q %q", Key(leaves[0]), Key(leaves[1]))
	}
	// A subcomponent reached through a path that descends an unsplit
	// component renders the same key as enumeration does.
	m = hl7.Parse([]byte("MSH|^~\\&|A\rZZZ|A&B"))
	p, _ := hl7.ParsePath("ZZZ-1.1.2")
	if got := Key(m.Resolve(p)[0]); got != "ZZZ.1.1.2" {
		t.Errorf("path-scoped key = %q", got)
	}
}

// TestKeyRoundTrip checks, over the whole corpus, that every emitted key is
// the collapsed path of a leaf that resolves to exactly itself, and that
// keys whose segment identifier the path grammar accepts survive a textual
// round trip through ParsePath.
func TestKeyRoundTrip(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "corpus", "*.hl7"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus: %v", err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range hl7.Ingest(src) {
				m := item.Message
				seen := map[string]bool{}
				for _, leaf := range m.Leaves() {
					key := Key(leaf)
					if seen[key] {
						t.Errorf("duplicate key %q", key)
					}
					seen[key] = true
					p := leaf.Path()
					if got := keyOf(p); got != key {
						t.Errorf("key %q != rendering of %q", key, p)
					}
					matches := m.Resolve(p)
					if len(matches) != 1 || matches[0].Span != leaf.Span {
						t.Errorf("key %q resolved to %+v, want the leaf %+v", key, matches, leaf)
					}
					if parsed, err := hl7.ParsePath(p.String()); err == nil && parsed != p {
						t.Errorf("key %q: %q reparsed as %+v", key, p, parsed)
					}
				}
			}
		})
	}
}

// keyOf renders a path in key form directly, as an independent check on
// Key: the segment identifier is percent-encoded byte-wise, every byte that
// is not an ASCII letter or digit as %XX in uppercase.
func keyOf(p hl7.Path) string {
	var sb strings.Builder
	for i := 0; i < len(p.Segment); i++ {
		c := p.Segment[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "%%%02X", c)
		}
	}
	s := sb.String()
	if p.SegmentOccurrence > 0 {
		s += "[" + itoa(p.SegmentOccurrence) + "]"
	}
	if p.Field > 0 {
		s += "." + itoa(p.Field)
		if p.Repetition > 0 {
			s += "[" + itoa(p.Repetition) + "]"
		}
		if p.Component > 0 {
			s += "." + itoa(p.Component)
			if p.Subcomponent > 0 {
				s += "." + itoa(p.Subcomponent)
			}
		}
	}
	return s
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + itoa(n%10)
}

// jsonPair is one key/value of a rendered JSON object, in output order.
type jsonPair struct {
	key, value string
}

// renderPairs renders one message with --json and reads the object back as an
// ordered list of key/value tokens. Reading tokens rather than unmarshalling
// into a map keeps a repeated key visible, and decoding the output catches
// bytes the JSON encoder folds together (invalid UTF-8 becomes U+FFFD).
func renderPairs(t *testing.T, m *hl7.Message, path hl7.Path, scoped bool) []jsonPair {
	t.Helper()
	var buf bytes.Buffer
	writeJSON(&buf, []*hl7.Message{m}, path, scoped, false, false, false)
	dec := json.NewDecoder(&buf)
	tok, err := dec.Token()
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		t.Fatalf("output is not an object: %v", tok)
	}
	var pairs []jsonPair
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			t.Fatalf("key token: %v", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			t.Fatalf("key token is %T, want string", keyTok)
		}
		var value string
		if err := dec.Decode(&value); err != nil {
			t.Fatalf("value token: %v", err)
		}
		pairs = append(pairs, jsonPair{key, value})
	}
	return pairs
}

// TestJSONKeyEncoding covers each scenario of the cli/json spec delta: in a
// key, the segment identifier keeps its ASCII letters and digits and every
// other byte is % plus two uppercase hex digits.
func TestJSONKeyEncoding(t *testing.T) {
	msh := []jsonPair{{"MSH.1", "|"}, {"MSH.2", "^~\\&"}, {"MSH.3", "A"}}
	tests := []struct {
		name  string
		input string
		path  string // empty renders the whole message
		want  []jsonPair
	}{
		{
			name:  "identifier that imitates a field",
			input: "MSH|^~\\&|A\rPID|1||123||DOE^JOHN\rPID.5|EVIL",
			want: append(append([]jsonPair{}, msh...),
				jsonPair{"PID.1", "1"}, jsonPair{"PID.3", "123"},
				jsonPair{"PID.5.1", "DOE"}, jsonPair{"PID.5.2", "JOHN"},
				jsonPair{"PID%2E5.1", "EVIL"}),
		},
		{
			name:  "identifier that imitates an occurrence",
			input: "MSH|^~\\&|A\rOBX|1|ST|X\rOBX|2|ST|Y\rOBX[2]|EVIL",
			want: append(append([]jsonPair{}, msh...),
				jsonPair{"OBX[1].1", "1"}, jsonPair{"OBX[1].2", "ST"}, jsonPair{"OBX[1].3", "X"},
				jsonPair{"OBX[2].1", "2"}, jsonPair{"OBX[2].2", "ST"}, jsonPair{"OBX[2].3", "Y"},
				jsonPair{"OBX%5B2%5D.1", "EVIL"}),
		},
		{
			name:  "identifier that imitates an escape",
			input: "MSH|^~\\&|A\rA.B|x\rA%2EB|y",
			want: append(append([]jsonPair{}, msh...),
				jsonPair{"A%2EB.1", "x"}, jsonPair{"A%252EB.1", "y"}),
		},
		{
			name:  "identifiers that are not valid UTF-8",
			input: "MSH|^~\\&|A\r\xFE|q\r\xFF|r",
			want: append(append([]jsonPair{}, msh...),
				jsonPair{"%FE.1", "q"}, jsonPair{"%FF.1", "r"}),
		},
		{
			name:  "conventional identifiers keep their keys",
			input: "MSH|^~\\&|A\rPID|1\rZIS|2\rzpd|3",
			want: append(append([]jsonPair{}, msh...),
				jsonPair{"PID.1", "1"}, jsonPair{"ZIS.1", "2"}, jsonPair{"zpd.1", "3"}),
		},
		{
			name:  "empty identifier",
			input: "MSH|^~\\&|A\r|x",
			want:  append(append([]jsonPair{}, msh...), jsonPair{".1", "x"}),
		},
		{
			name:  "two empty identifiers",
			input: "MSH|^~\\&|A\r|x\r|y",
			want:  append(append([]jsonPair{}, msh...), jsonPair{"[1].1", "x"}, jsonPair{"[2].1", "y"}),
		},
		{
			name:  "scoped output encodes the same",
			input: "MSH|^~\\&|A\rA%B|q",
			path:  "A%B-1",
			want:  []jsonPair{{"A%25B.1", "q"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := hl7.Parse([]byte(tc.input))
			var path hl7.Path
			scoped := false
			if tc.path != "" {
				p, err := hl7.ParsePath(tc.path)
				if err != nil {
					t.Fatal(err)
				}
				path, scoped = p, true
			}
			got := renderPairs(t, m, path, scoped)
			if len(got) != len(tc.want) {
				t.Fatalf("pairs = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("pair %d = %q: %q, want %q: %q", i, got[i].key, got[i].value, tc.want[i].key, tc.want[i].value)
				}
			}
		})
	}
}

// cliPathologicalInputs is a copy of the hl7 package's never-fail table,
// which is not exported: empty, whitespace, bare terminators, truncated
// headers, delimiters with no content, and lines that are not HL7 at all.
var cliPathologicalInputs = []struct {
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

// FuzzJSONKeys holds the uniqueness guarantee against arbitrary input: the
// keys of the JSON output, read as tokens, are distinct. CI fuzzes only
// hl7.FuzzParse, so this target runs only its seeds.
func FuzzJSONKeys(f *testing.F) {
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "corpus", "*.hl7"))
	if err != nil || len(files) == 0 {
		f.Fatalf("no corpus: %v", err)
	}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src)
	}
	for _, tc := range cliPathologicalInputs {
		f.Add([]byte(tc.Input))
	}
	f.Add([]byte{0x00, 0xFF, 0xFE, 0x0B, 'h', 'a', 'l', 'f', 0x0D, 0x80, 0x81})
	f.Add([]byte("MSH|^~\\&|A\rPID|1||123||DOE^JOHN\rPID.5|EVIL"))
	f.Add([]byte("MSH|^~\\&|A\rOBX|1|ST|X\rOBX|2|ST|Y\rOBX[2]|EVIL"))
	f.Add([]byte("MSH|^~\\&|A\rA.B|x\rA%2EB|y"))
	f.Add([]byte("MSH|^~\\&|A\r\xFE|q\r\xFF|r"))

	f.Fuzz(func(t *testing.T, input []byte) {
		m := hl7.Parse(input)
		var buf bytes.Buffer
		writeJSON(&buf, []*hl7.Message{m}, hl7.Path{}, false, false, false, false)
		dec := json.NewDecoder(&buf)
		tok, err := dec.Token()
		if err != nil {
			t.Fatalf("decode output: %v", err)
		}
		if d, ok := tok.(json.Delim); !ok || d != '{' {
			t.Fatalf("output is not an object: %v", tok)
		}
		seen := map[string]bool{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				t.Fatalf("key token: %v", err)
			}
			key, ok := keyTok.(string)
			if !ok {
				t.Fatalf("key token is %T, want string", keyTok)
			}
			if seen[key] {
				t.Fatalf("duplicate key %q in JSON output of %q", key, input)
			}
			seen[key] = true
			var value any
			if err := dec.Decode(&value); err != nil {
				t.Fatalf("value token: %v", err)
			}
		}
	})
}

// TestJSONKeysUnique holds the spec's core requirement: no two leaves of a
// message render to the same JSON key, read from the output as tokens, so a
// map cannot hide a repeated key and bytes that collide only in the JSON
// encoding (0xFE and 0xFF both become U+FFFD) are caught.
func TestJSONKeysUnique(t *testing.T) {
	inputs := []string{
		"MSH|^~\\&|A\rPID|1||123||DOE^JOHN\rPID.5|EVIL",
		"MSH|^~\\&|A\rOBX|1|ST|X\rOBX|2|ST|Y\rOBX[2]|EVIL",
		"MSH|^~\\&|A\rA.B|x\rA%2EB|y",
		"MSH|^~\\&|A\r\xFE|q\r\xFF|r",
	}
	for _, tc := range cliPathologicalInputs {
		inputs = append(inputs, tc.Input)
	}
	for _, input := range inputs {
		m := hl7.Parse([]byte(input))
		pairs := renderPairs(t, m, hl7.Path{}, false)
		seen := map[string]bool{}
		for _, p := range pairs {
			if seen[p.key] {
				t.Errorf("input %q: duplicate key %q in JSON output", input, p.key)
			}
			seen[p.key] = true
		}
	}
}
