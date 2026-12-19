package cli

import (
	"os"
	"path/filepath"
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

// keyOf renders a path in key form directly, as an independent check on Key.
func keyOf(p hl7.Path) string {
	s := p.Segment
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
