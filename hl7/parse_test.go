package hl7

import (
	"bytes"
	"testing"
)

// hasDiagnostic reports whether the message carries a diagnostic of a kind.
func hasDiagnostic(m *Message, kind DiagnosticKind) bool {
	for _, d := range m.Diagnostics {
		if d.Kind == kind {
			return true
		}
	}
	return false
}

// segmentIDs lists a message's segment identifiers in order.
func segmentIDs(m *Message) []string {
	ids := make([]string, 0, len(m.Segments))
	for _, segment := range m.Segments {
		ids = append(ids, m.SegmentID(segment))
	}
	return ids
}

// fieldValue reads a field's raw text, or "" when the field is absent.
func fieldValue(t *testing.T, m *Message, segmentID string, number int) string {
	t.Helper()
	segment := m.Segment(segmentID)
	if segment == nil {
		t.Fatalf("message has no %s segment", segmentID)
	}
	field := segment.Field(number)
	if field == nil {
		return ""
	}
	return string(m.Raw(field.Span))
}

func TestDelimiterDiscovery(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		want       Delimiters
		incomplete bool
		missing    bool
	}{
		{
			name:  "from MSH",
			input: `MSH|^~\&|APP|FAC|||20240101||ADT^A01|1|P|2.5.1`,
			want:  StandardDelimiters(),
		},
		{
			name:  "from FHS",
			input: `FHS|^~\&|BATCHAPP|BATCHFAC`,
			want:  StandardDelimiters(),
			// An FHS-only item still has no MSH, which is worth reporting.
			missing: true,
		},
		{
			name:    "from BHS",
			input:   `BHS|^~\&|BATCHAPP|BATCHFAC`,
			want:    StandardDelimiters(),
			missing: true,
		},
		{
			name:  "MSH wins over a preceding FHS",
			input: "FHS|^~\\&|BATCHAPP\rMSH#*+!%#WEIRDAPP",
			want: Delimiters{
				Field:        '#',
				Component:    Declared('*'),
				Repetition:   Declared('+'),
				Escape:       Declared('!'),
				Subcomponent: Declared('%'),
			},
		},
		{
			name:  "nonstandard characters honored exactly",
			input: `MSH#*+!%#WEIRDAPP#WEIRDFAC###20240101120000##ADT*A04#NSD-1#P#2.5`,
			want: Delimiters{
				Field:        '#',
				Component:    Declared('*'),
				Repetition:   Declared('+'),
				Escape:       Declared('!'),
				Subcomponent: Declared('%'),
			},
		},
		{
			name:  "fifth truncation character tolerated",
			input: `MSH|^~\&#|APP|FAC|||20240101||ADT^A01|1|P|2.7`,
			want:  StandardDelimiters(),
		},
		{
			name:       "three encoding characters",
			input:      `MSH|^~\|APP`,
			want:       Delimiters{Field: '|', Component: Declared('^'), Repetition: Declared('~'), Escape: Declared('\\')},
			incomplete: true,
		},
		{
			name:       "one encoding character",
			input:      `MSH|^`,
			want:       Delimiters{Field: '|', Component: Declared('^')},
			incomplete: true,
		},
		{
			name:       "no encoding characters",
			input:      `MSH|`,
			want:       Delimiters{Field: '|'},
			incomplete: true,
		},
		{
			name:       "header ends before the field separator",
			input:      `MSH`,
			want:       StandardDelimiters(),
			incomplete: true,
		},
		{
			name:    "no header segment falls back to the conventional set",
			input:   "PID|1||12345^^^FAC^MR\rOBX|1|TX|^Obs",
			want:    StandardDelimiters(),
			missing: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Parse([]byte(tc.input))
			if m.Delimiters != tc.want {
				t.Errorf("Delimiters = %+v, want %+v", m.Delimiters, tc.want)
			}
			if got := hasDiagnostic(m, DiagnosticIncompleteEncodingCharacters); got != tc.incomplete {
				t.Errorf("incomplete-encoding diagnostic = %v, want %v (%v)", got, tc.incomplete, m.Diagnostics)
			}
			if got := hasDiagnostic(m, DiagnosticMissingHeaderSegment); got != tc.missing {
				t.Errorf("missing-header diagnostic = %v, want %v (%v)", got, tc.missing, m.Diagnostics)
			}
		})
	}
}

func TestSegmentScanning(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantIDs []string
	}{
		{"carriage returns", "MSH|^~\\&|A\rPID|1\rOBX|1", []string{"MSH", "PID", "OBX"}},
		{"line feeds", "MSH|^~\\&|A\nPID|1\nOBX|1", []string{"MSH", "PID", "OBX"}},
		{"carriage return line feed", "MSH|^~\\&|A\r\nPID|1\r\nOBX|1", []string{"MSH", "PID", "OBX"}},
		{"mixed terminators", "MSH|^~\\&|A\rPID|1\nNK1|1\r\nOBX|1", []string{"MSH", "PID", "NK1", "OBX"}},
		{"trailing terminator", "MSH|^~\\&|A\rPID|1\r", []string{"MSH", "PID"}},
		{"blank lines between segments", "MSH|^~\\&|A\r\rPID|1\r\n\r\nOBX|1", []string{"MSH", "PID", "OBX"}},
		{"whitespace-only lines", "MSH|^~\\&|A\r   \rPID|1\r\t\r", []string{"MSH", "PID"}},
		{"only terminators", "\r\r\r\n\n", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Parse([]byte(tc.input))
			got := segmentIDs(m)
			if len(got) != len(tc.wantIDs) {
				t.Fatalf("segments = %v, want %v", got, tc.wantIDs)
			}
			for i := range got {
				if got[i] != tc.wantIDs[i] {
					t.Fatalf("segments = %v, want %v", got, tc.wantIDs)
				}
			}
			// Blank lines are skipped as segments but never dropped as bytes.
			if !bytes.Equal(m.Serialize(), []byte(tc.input)) {
				t.Error("serialization is not byte-identical")
			}
		})
	}
}

func TestTreeIsDirectlyNavigable(t *testing.T) {
	m := Parse(corpusFixture(t, "vxu_v04.hl7"))
	// Traversal uses struct fields only — no accessor methods, no iteration
	// API — which is what the exported-structs decision buys callers.
	levels := 0
	for _, segment := range m.Segments {
		for _, field := range segment.Fields {
			for _, repetition := range field.Repetitions {
				for _, component := range repetition.Components {
					for range component.Subcomponents {
						levels++
					}
				}
			}
		}
	}
	if levels == 0 {
		t.Fatal("no subcomponents reachable by direct traversal")
	}
	if len(m.Source) == 0 || m.Delimiters.Field == 0 || len(m.Segments) == 0 {
		t.Fatal("Message must carry Source, Delimiters, and Segments")
	}
	if m.Diagnostics == nil && len(m.Diagnostics) != 0 {
		t.Fatal("Diagnostics must be present as a field")
	}
}

func TestHeaderFieldNumbering(t *testing.T) {
	m := Parse(corpusFixture(t, "vxu_v04.hl7"))

	msh := m.Segment("MSH")
	if msh == nil {
		t.Fatal("no MSH segment")
	}
	if got := fieldValue(t, m, "MSH", 1); got != "|" {
		t.Errorf("MSH-1 = %q, want %q", got, "|")
	}
	if got := fieldValue(t, m, "MSH", 2); got != `^~\&` {
		t.Errorf("MSH-2 = %q, want %q", got, `^~\&`)
	}
	for _, number := range []int{1, 2} {
		if reps := msh.Field(number).Repetitions; len(reps) != 0 {
			t.Errorf("MSH-%d must not be decomposed, got %d repetitions", number, len(reps))
		}
	}
	if got := fieldValue(t, m, "MSH", 9); got != "VXU^V04^VXU_V04" {
		t.Errorf("MSH-9 = %q, want the message type", got)
	}
	if msh.Field(3) == nil {
		t.Error("MSH-3 should exist; token 2 is field 3")
	}

	// PID-3 sits past several empty fields, so its number must come from
	// counting tokens rather than from counting non-empty ones.
	if got := fieldValue(t, m, "PID", 3); got != "D26376273^^^NIST MPI^MR" {
		t.Errorf("PID-3 = %q, want the patient identifier list", got)
	}
	if reps := m.Segment("PID").Field(3).Repetitions; len(reps) != 1 {
		t.Errorf("PID-3 repetitions = %d, want 1", len(reps))
	}
	// The RSP fixture repeats PID-3; the field keeps its separator and
	// splits into one repetition per identifier.
	rsp := Parse(corpusFixture(t, "rsp_k11.hl7"))
	if got := fieldValue(t, rsp, "PID", 3); got != "123456^^^MYEHR^MR~987633^^^MYIIS^SR" {
		t.Errorf("RSP PID-3 = %q, want both patient identifiers", got)
	}
	if reps := rsp.Segment("PID").Field(3).Repetitions; len(reps) != 2 {
		t.Errorf("RSP PID-3 repetitions = %d, want 2", len(reps))
	}
	if got := fieldValue(t, m, "PID", 2); got != "" {
		t.Errorf("PID-2 = %q, want empty", got)
	}

	// A non-header segment numbers token i as field i+1.
	pid := m.Segment("PID")
	if pid.Fields[0].Number != 1 {
		t.Errorf("first PID field number = %d, want 1", pid.Fields[0].Number)
	}
}

func TestNonHeaderSegmentsUseHeaderNumberingOnlyForHeaders(t *testing.T) {
	m := Parse([]byte("MSH|^~\\&|A\rFHS|^~\\&|B\rBHS|^~\\&|C\rZZZ|^~\\&|D"))
	for _, id := range []string{"MSH", "FHS", "BHS"} {
		if got := fieldValue(t, m, id, 1); got != "|" {
			t.Errorf("%s-1 = %q, want the field separator", id, got)
		}
		if got := fieldValue(t, m, id, 3); got == "" {
			t.Errorf("%s-3 should hold the first ordinary field", id)
		}
	}
	if got := fieldValue(t, m, "ZZZ", 1); got != `^~\&` {
		t.Errorf("ZZZ-1 = %q, want the first token after the identifier", got)
	}
}

func TestElementDecomposition(t *testing.T) {
	tests := []struct {
		name           string
		content        string
		wantReps       int
		wantComponents []string
		wantSubs       [][]string
	}{
		{
			name:           "undivided value",
			content:        "VALUE",
			wantReps:       1,
			wantComponents: []string{"VALUE"},
			wantSubs:       [][]string{{"VALUE"}},
		},
		{
			name:           "empty value still decomposes",
			content:        "",
			wantReps:       1,
			wantComponents: []string{""},
			wantSubs:       [][]string{{""}},
		},
		{
			name:           "two components",
			content:        "A^B",
			wantReps:       1,
			wantComponents: []string{"A", "B"},
			wantSubs:       [][]string{{"A"}, {"B"}},
		},
		{
			name:           "trailing separator",
			content:        "A^",
			wantReps:       1,
			wantComponents: []string{"A", ""},
			wantSubs:       [][]string{{"A"}, {""}},
		},
		{
			name:           "leading separator",
			content:        "^A",
			wantReps:       1,
			wantComponents: []string{"", "A"},
			wantSubs:       [][]string{{""}, {"A"}},
		},
		{
			name:           "separator alone",
			content:        "^",
			wantReps:       1,
			wantComponents: []string{"", ""},
			wantSubs:       [][]string{{""}, {""}},
		},
		{
			name:           "repetitions",
			content:        "A~B~C",
			wantReps:       3,
			wantComponents: []string{"A"},
			wantSubs:       [][]string{{"A"}},
		},
		{
			name:           "subcomponents",
			content:        "A&B^C",
			wantReps:       1,
			wantComponents: []string{"A&B", "C"},
			wantSubs:       [][]string{{"A", "B"}, {"C"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Parse([]byte("MSH|^~\\&|A\rZZZ|" + tc.content))
			field := m.Segment("ZZZ").Field(1)
			if field == nil {
				t.Fatal("ZZZ-1 missing")
			}
			if len(field.Repetitions) != tc.wantReps {
				t.Fatalf("repetitions = %d, want %d", len(field.Repetitions), tc.wantReps)
			}
			first := field.Repetitions[0]
			if len(first.Components) != len(tc.wantComponents) {
				t.Fatalf("components = %d, want %d", len(first.Components), len(tc.wantComponents))
			}
			for i, component := range first.Components {
				if got := string(m.Raw(component.Span)); got != tc.wantComponents[i] {
					t.Errorf("component %d = %q, want %q", i+1, got, tc.wantComponents[i])
				}
				if len(component.Subcomponents) != len(tc.wantSubs[i]) {
					t.Fatalf("component %d subcomponents = %d, want %d",
						i+1, len(component.Subcomponents), len(tc.wantSubs[i]))
				}
				for j, sub := range component.Subcomponents {
					if got := string(m.Raw(sub.Span)); got != tc.wantSubs[i][j] {
						t.Errorf("component %d subcomponent %d = %q, want %q", i+1, j+1, got, tc.wantSubs[i][j])
					}
				}
			}
		})
	}
}

func TestUndeclaredLevelsYieldOneChild(t *testing.T) {
	// MSH-2 declares only the component separator, so repetition, escape, and
	// subcomponent levels are absent and never split — the same shape as a
	// delimiter that simply did not appear.
	m := Parse([]byte("MSH|^|A\rZZZ|a~b&c^d"))
	if m.Delimiters.Repetition.Present || m.Delimiters.Subcomponent.Present {
		t.Fatalf("delimiters = %+v, want repetition and subcomponent absent", m.Delimiters)
	}
	field := m.Segment("ZZZ").Field(1)
	if len(field.Repetitions) != 1 {
		t.Fatalf("repetitions = %d, want 1", len(field.Repetitions))
	}
	components := field.Repetitions[0].Components
	if len(components) != 2 {
		t.Fatalf("components = %d, want 2", len(components))
	}
	for i, component := range components {
		if len(component.Subcomponents) != 1 {
			t.Errorf("component %d subcomponents = %d, want 1", i+1, len(component.Subcomponents))
		}
	}
	if got := string(m.Raw(components[0].Span)); got != "a~b&c" {
		t.Errorf("component 1 = %q, want the undivided text", got)
	}
}

func TestSegmentOccurrences(t *testing.T) {
	m := Parse(corpusFixture(t, "oru_r01.hl7"))
	obx := 0
	for _, segment := range m.Segments {
		if m.SegmentID(segment) != "OBX" {
			continue
		}
		obx++
		if segment.Occurrence != obx {
			t.Errorf("OBX %d carries occurrence %d", obx, segment.Occurrence)
		}
	}
	if obx < 2 {
		t.Fatalf("fixture has %d OBX segments, want more than one", obx)
	}
	if got := m.Segment("MSH").Occurrence; got != 1 {
		t.Errorf("MSH occurrence = %d, want 1", got)
	}
}

func TestParseNeverFails(t *testing.T) {
	for _, tc := range pathologicalInputs {
		t.Run(tc.Name, func(t *testing.T) {
			m := Parse([]byte(tc.Input))
			if m == nil {
				t.Fatal("Parse returned nil")
			}
			if !bytes.Equal(m.Serialize(), []byte(tc.Input)) {
				t.Error("serialization is not byte-identical")
			}
		})
	}
	t.Run("parsing does not normalize framed input", func(t *testing.T) {
		m := Parse(mllpFramed)
		if !bytes.Equal(m.Serialize(), mllpFramed) {
			t.Error("framing bytes must be preserved verbatim by Parse")
		}
		if m.Source[0] != 0x0B {
			t.Error("Parse must not strip the MLLP start byte; that is Ingest's job")
		}
	})
	t.Run("binary garbage", func(t *testing.T) {
		m := Parse(binaryGarbage)
		if !bytes.Equal(m.Serialize(), binaryGarbage) {
			t.Error("serialization is not byte-identical")
		}
		if len(m.Segments) == 0 || len(m.Diagnostics) == 0 {
			t.Error("binary content should yield segments and diagnostics")
		}
	})
}

func TestParseDiagnostics(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  DiagnosticKind
	}{
		{"empty input", "", DiagnosticEmptyInput},
		{"whitespace only", " ", DiagnosticEmptyInput},
		{"terminators only", "\r\r\r\n\n", DiagnosticEmptyInput},
		{"no header segment", "PID|1||12345", DiagnosticMissingHeaderSegment},
		{"content before the header", "PID|1||12345\rMSH|^~\\&|A", DiagnosticMissingHeaderSegment},
		{"short encoding characters", `MSH|^`, DiagnosticIncompleteEncodingCharacters},
		{"unusual segment identifier", "MSH|^~\\&|A\rONLY ONE WEIRD LINE", DiagnosticUnusualSegmentIdentifier},
		{"identifier alone", "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID", DiagnosticTruncatedSegment},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Parse([]byte(tc.input))
			if !hasDiagnostic(m, tc.want) {
				t.Errorf("diagnostics = %v, want one of kind %s", m.Diagnostics, tc.want)
			}
		})
	}

	t.Run("a later MSH still supplies the delimiters", func(t *testing.T) {
		m := Parse([]byte("PID|1||X\rMSH|#*+!%|A\rOBX|1#2"))
		if !hasDiagnostic(m, DiagnosticMissingHeaderSegment) {
			t.Errorf("diagnostics = %v, want missingHeaderSegment", m.Diagnostics)
		}
		if got := m.Delimiters.Component; got != Declared('#') {
			t.Errorf("component delimiter = %+v, want '#'", got)
		}
	})

	t.Run("a header-first message has no missing-header diagnostic", func(t *testing.T) {
		for _, input := range []string{"MSH|^~\\&|A\rPID|1", "FHS|^~\\&|F\rMSH|^~\\&|A", "BHS|^~\\&|B\rMSH|^~\\&|A"} {
			if m := Parse([]byte(input)); hasDiagnostic(m, DiagnosticMissingHeaderSegment) {
				t.Errorf("%q: unexpected diagnostics %v", input, m.Diagnostics)
			}
		}
	})

	t.Run("unusual identifier is still represented", func(t *testing.T) {
		m := Parse([]byte("ONLY ONE WEIRD LINE WITH NO DELIMITERS AT ALL"))
		if len(m.Segments) != 1 {
			t.Fatalf("segments = %d, want 1", len(m.Segments))
		}
		if got := string(m.Raw(m.Segments[0].Span)); got != "ONLY ONE WEIRD LINE WITH NO DELIMITERS AT ALL" {
			t.Errorf("segment text = %q", got)
		}
	})

	t.Run("a well-formed message has no diagnostics", func(t *testing.T) {
		m := Parse(corpusFixture(t, "vxu_v04.hl7"))
		if len(m.Diagnostics) != 0 {
			t.Errorf("diagnostics = %v, want none", m.Diagnostics)
		}
	})
}

func TestRawAliasesSource(t *testing.T) {
	src := []byte("MSH|^~\\&|APP|FAC\rPID|1||12345")
	m := Parse(src)

	if &m.Source[0] != &src[0] {
		t.Fatal("Parse copied its input; the message must alias it")
	}
	field := m.Segment("PID").Field(3)
	raw := m.Raw(field.Span)
	if string(raw) != "12345" {
		t.Fatalf("Raw = %q, want %q", raw, "12345")
	}
	if &raw[0] != &m.Source[field.Span.Start] {
		t.Error("Raw copied; it must return a subslice of Source")
	}

	// Out-of-range and reversed spans clamp rather than panic.
	if got := m.Raw(Span{Start: -5, End: 4}); string(got) != "MSH|" {
		t.Errorf("clamped Raw = %q, want %q", got, "MSH|")
	}
	if got := m.Raw(Span{Start: len(src) + 10, End: len(src) + 20}); len(got) != 0 {
		t.Errorf("out-of-range Raw = %q, want empty", got)
	}
	if got := m.Raw(Span{Start: 6, End: 2}); len(got) != 0 {
		t.Errorf("reversed Raw = %q, want empty", got)
	}
}
