package hl7

import (
	"bytes"
	"testing"
)

// resolveCase is one row of a resolve table: a path, and the expected
// decoded values in order (nil means no matches).
type resolveCase struct {
	Path string
	Want []string
}

func runResolveTable(t *testing.T, m *Message, valueOf func(Match) string, cases []resolveCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.Path, func(t *testing.T) {
			p, err := ParsePath(tc.Path)
			if err != nil {
				t.Fatal(err)
			}
			matches := m.Resolve(p)
			if len(matches) != len(tc.Want) {
				t.Fatalf("Resolve(%q) returned %d matches %+v, want %d", tc.Path, len(matches), matches, len(tc.Want))
			}
			for i, match := range matches {
				if got := valueOf(match); got != tc.Want[i] {
					t.Errorf("match %d = %q, want %q", i, got, tc.Want[i])
				}
				if match.Span.Start < 0 || match.Span.End > len(m.Source) || match.Span.End < match.Span.Start {
					t.Errorf("match %d span %+v is outside the source", i, match.Span)
				}
			}
		})
	}
}

func TestResolveVXU(t *testing.T) {
	m := Parse(corpusFixture(t, "vxu_v04.hl7"))
	valueOf := func(match Match) string { return m.Value(match.Span) }
	runResolveTable(t, m, valueOf, []resolveCase{
		{"PID-5.1", []string{"Snow"}},
		{"PID-5.2", []string{"Madelynn"}},
		{"PID-3", []string{"D26376273^^^NIST MPI^MR"}},
		{"PID-3.1", []string{"D26376273"}},
		{"PID-3(2).1", nil},
		{"PID-2", []string{""}},
		{"MSH-9.1", []string{"VXU"}},
		{"MSH-12", []string{"2.5.1"}},
		{"OBX-3.1", []string{"64994-7"}},
		{"OBX[*]-3.1", []string{"64994-7", "30956-7", "29768-9", "29769-7"}},
		{"ZZZ-1", nil},
	})

	t.Run("segment-only match", func(t *testing.T) {
		matches := m.Resolve(Path{Segment: "PID"})
		if len(matches) != 1 {
			t.Fatalf("got %d matches", len(matches))
		}
		got := matches[0]
		if got.Field != 0 || got.Repetition != 0 || got.Component != 0 || got.Subcomponent != 0 {
			t.Errorf("segment match has sub-indices: %+v", got)
		}
		if !bytes.HasPrefix(m.Raw(got.Span), []byte("PID|1||D26376273")) {
			t.Errorf("segment span is %q", m.Raw(got.Span))
		}
		if got.SegmentOccurrence != 1 || got.Segment != 2 {
			t.Errorf("position = %+v", got)
		}
	})

	t.Run("empty field has empty span at its position", func(t *testing.T) {
		matches := m.Resolve(Path{Segment: "PID", Field: 2})
		if len(matches) != 1 || !matches[0].Span.IsEmpty() {
			t.Fatalf("got %+v", matches)
		}
		start := matches[0].Span.Start
		if m.Source[start-1] != '|' || m.Source[start] != '|' {
			t.Errorf("empty PID-2 at %d is not between two field separators", start)
		}
	})

}

// TestResolveRSP covers repetition selection: the RSP fixture's PID-3
// carries two patient identifiers.
func TestResolveRSP(t *testing.T) {
	m := Parse(corpusFixture(t, "rsp_k11.hl7"))
	valueOf := func(match Match) string { return m.Value(match.Span) }
	runResolveTable(t, m, valueOf, []resolveCase{
		{"PID-3", []string{"123456^^^MYEHR^MR~987633^^^MYIIS^SR"}},
		{"PID-3(*).1", []string{"123456", "987633"}},
		{"PID-3(2).1", []string{"987633"}},
		{"PID-3.1", []string{"123456"}},
		{"PID-3(*)", []string{"123456^^^MYEHR^MR", "987633^^^MYIIS^SR"}},
		{"PID-3(3).1", nil},
		{"MSH-9.1", []string{"RSP"}},
	})

	t.Run("whole field spans the repetition separator", func(t *testing.T) {
		matches := m.Resolve(Path{Segment: "PID", Field: 3})
		if n := bytes.Count(m.Raw(matches[0].Span), []byte("~")); n != 1 {
			t.Errorf("PID-3 raw has %d repetition separators, want 1", n)
		}
	})
}

func TestResolveORU(t *testing.T) {
	m := Parse(corpusFixture(t, "oru_r01.hl7"))
	valueOf := func(match Match) string { return m.Value(match.Span) }
	runResolveTable(t, m, valueOf, []resolveCase{
		{"OBX[*]-3.1", []string{"11156-7", "11273-0", "20509-6", "20570-8", "11125-2", "23761-0", "26450-7", "26478-8", "26485-3", "30180-4"}},
		{"OBX[2]-3.1", []string{"11273-0"}},
		{"OBX[3]-3.2", []string{"HEMOGLOBIN"}},
		{"OBX-3.1", []string{"11156-7"}},
		{"OBX[11]-3", nil},
		{"OBX[*]-1", []string{"1", "2", "3", "4", "5", "1", "2", "3", "4", "5"}},
		{"OBX[1]-5", []string{""}},
		{"OBR[2]-4.1", []string{"26464-8"}},
	})

	t.Run("empty components and escapes", func(t *testing.T) {
		m, valueOf := parseMessage(t, "MSH|^~\\&|A\rOBX|1|ST|^EMPTY OBS\rNTE|1|L|Separators: \\F\\ \\S\\ \\R\\ \\T\\ \\E\\ and hex \\X0A\\ done\r")
		runResolveTable(t, m, valueOf, []resolveCase{
			{"OBX-3.1", []string{""}},
			{"OBX-3.2", []string{"EMPTY OBS"}},
			{"NTE-3", []string{"Separators: | ^ ~ & \\ and hex \n done"}},
		})
	})

	t.Run("occurrences are numbered in order", func(t *testing.T) {
		matches := m.Resolve(Path{Segment: "OBX", SegmentOccurrence: All, Field: 3, Component: 1})
		for i, match := range matches {
			if match.SegmentOccurrence != i+1 {
				t.Errorf("match %d has occurrence %d", i, match.SegmentOccurrence)
			}
		}
	})

	t.Run("both wildcards combine", func(t *testing.T) {
		m, valueOf := parseMessage(t, "MSH|^~\\&|A\rOBX|1|ST|X||a~b\rOBX|2|ST|Y||c~d\r")
		matches := m.Resolve(Path{Segment: "OBX", SegmentOccurrence: All, Field: 5, Repetition: All})
		var got []string
		for _, match := range matches {
			got = append(got, valueOf(match))
		}
		want := []string{"a", "b", "c", "d"}
		if len(got) != 4 {
			t.Fatalf("got %v", got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("got %v, want %v", got, want)
			}
			if matches[i].SegmentOccurrence != i/2+1 || matches[i].Repetition != i%2+1 {
				t.Errorf("match %d position %+v", i, matches[i])
			}
		}
	})
}

func TestResolveUnsplitAndMissing(t *testing.T) {
	m, valueOf := parseMessage(t, "MSH|^~\\&|A\rPID|1||X||SMITH||19700101|F|\r")
	runResolveTable(t, m, valueOf, []resolveCase{
		{"PID-8", []string{"F"}},
		{"PID-8.1", []string{"F"}},
		{"PID-8.1.1", []string{"F"}},
		{"PID-8(1)", []string{"F"}},
		{"PID-8(1).1.1", []string{"F"}},
		{"PID-8.2", nil},
		{"PID-8.1.2", nil},
		{"PID-8(2)", nil},
		{"PID-5.2", nil},
		{"PID-9", []string{""}},
		{"PID-10", nil},
		{"PID-40", nil},
		{"ZZZ-1", nil},
		{"pid-1", nil},
	})

	t.Run("unsplit descent yields the field span", func(t *testing.T) {
		whole := m.Resolve(Path{Segment: "PID", Field: 8})[0].Span
		for _, p := range []Path{
			{Segment: "PID", Field: 8, Component: 1},
			{Segment: "PID", Field: 8, Component: 1, Subcomponent: 1},
		} {
			got := m.Resolve(p)
			if len(got) != 1 || got[0].Span != whole {
				t.Errorf("%s resolved to %+v, want span %+v", p, got, whole)
			}
		}
	})

	t.Run("degenerate paths resolve to nothing", func(t *testing.T) {
		for _, p := range []Path{
			{Segment: "PID", Component: 2},
			{Segment: "PID", Repetition: 1},
			{Segment: "PID", Field: 5, Subcomponent: 1},
			{Segment: "PID", Field: All},
			{Segment: "PID", Field: 5, Component: All},
			{Segment: "PID", Field: 5, Component: 1, Subcomponent: All},
			{Segment: "PID", SegmentOccurrence: -2, Field: 5},
			{Segment: "PID", Field: 5, Repetition: -2},
		} {
			if got := m.Resolve(p); got != nil {
				t.Errorf("Resolve(%+v) = %+v, want nil", p, got)
			}
		}
	})
}

func TestResolveHeaderDelimiterFields(t *testing.T) {
	m := Parse(corpusFixture(t, "vxu_v04.hl7"))
	raw := func(p string) []byte {
		t.Helper()
		path, err := ParsePath(p)
		if err != nil {
			t.Fatal(err)
		}
		matches := m.Resolve(path)
		if len(matches) != 1 {
			t.Fatalf("%s: %d matches", p, len(matches))
		}
		return m.Raw(matches[0].Span)
	}
	if got := raw("MSH-1"); !bytes.Equal(got, []byte("|")) {
		t.Errorf("MSH-1 = %q", got)
	}
	if got := raw("MSH-2"); !bytes.Equal(got, []byte("^~\\&")) {
		t.Errorf("MSH-2 = %q", got)
	}
	for _, p := range []string{"MSH-1.1", "MSH-2.1", "MSH-2(1)", "MSH-2.1.1", "MSH-1(*)", "MSH-2(*).1"} {
		path, _ := ParsePath(p)
		if got := m.Resolve(path); len(got) != 0 {
			t.Errorf("%s resolved to %+v, want nothing", p, got)
		}
	}

	batch := Parse(corpusFixture(t, "batch.hl7"))
	for _, seg := range []string{"FHS", "BHS"} {
		for field, want := range map[int]string{1: "|", 2: "^~\\&"} {
			got := batch.Resolve(Path{Segment: seg, Field: field})
			if len(got) != 1 || string(batch.Raw(got[0].Span)) != want {
				t.Errorf("%s-%d = %+v", seg, field, got)
			}
			if sub := batch.Resolve(Path{Segment: seg, Field: field, Component: 1}); len(sub) != 0 {
				t.Errorf("%s-%d.1 resolved to %+v", seg, field, sub)
			}
		}
	}
	// batch.hl7 parses as one message with several MSH and PID segments.
	// Only the third PID carries this PID-7, so the occurrence index is
	// what selects it.
	if got := batch.Resolve(Path{Segment: "PID", SegmentOccurrence: 3, Field: 7}); len(got) != 1 || batch.Value(got[0].Span) != "20180808678923411" {
		t.Errorf("PID[3]-7 = %+v", got)
	}
	if got := batch.Resolve(Path{Segment: "PID", SegmentOccurrence: 2, Field: 7}); len(got) != 1 || batch.Value(got[0].Span) != "20180808" {
		t.Errorf("PID[2]-7 = %+v", got)
	}
}

func TestResolveDelimiterVariants(t *testing.T) {
	t.Run("nonstandard delimiters", func(t *testing.T) {
		m := Parse(corpusFixture(t, "nonstandard_delims.hl7"))
		valueOf := func(match Match) string { return m.Value(match.Span) }
		runResolveTable(t, m, valueOf, []resolveCase{
			{"PID-5.1", []string{"Child"}},
			{"PID-5.2", []string{"Robert"}},
			{"PID-3(*).1", []string{"123456", "987633"}},
			{"PID-3.4", []string{"MYEHR"}},
			{"MSH-9.2", []string{"K11"}},
			{"MSH-22.6.1", []string{"1.2.3.5"}},
		})
	})

	t.Run("conventional separators are data under other delimiters", func(t *testing.T) {
		m, valueOf := parseMessage(t, "MSH#*+!%#A\rZNS#value with | pipes that are not separators#a*b%c\r")
		runResolveTable(t, m, valueOf, []resolveCase{
			{"ZNS-1", []string{"value with | pipes that are not separators"}},
			{"ZNS-2.2.2", []string{"c"}},
		})
	})

	t.Run("short MSH-2 removes levels", func(t *testing.T) {
		m, valueOf := parseMessage(t, "MSH|^|A\rPID|1||A~B^C\r")
		runResolveTable(t, m, valueOf, []resolveCase{
			{"PID-3.1", []string{"A~B"}},
			{"PID-3.2", []string{"C"}},
			{"PID-3(2).1", nil},
			{"PID-3(1).1", []string{"A~B"}},
		})
	})

	t.Run("unusual segment identifiers", func(t *testing.T) {
		for name, input := range map[string][]byte{"z-heavy": []byte(zHeavy), "garbage.hl7": corpusFixture(t, "garbage.hl7")} {
			m := Parse(input)
			for i, segment := range m.Segments {
				id := m.SegmentID(segment)
				got := m.Resolve(Path{Segment: id, SegmentOccurrence: segment.Occurrence})
				found := false
				for _, match := range got {
					if match.Segment == i+1 && match.Span == segment.Span {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: segment %d %q not matched by its own identifier: %+v", name, i+1, id, got)
				}
			}
		}
	})
}

// TestCollapseRules renders both a Match and the equivalent Hit for each
// rule and requires them to agree with each other and the expectation.
func TestCollapseRules(t *testing.T) {
	cases := []struct {
		Name    string
		Message string
		Path    Path   // a fully specified path to resolve
		Want    string // canonical rendering
	}{
		{"occurrence shown when repeated", "MSH|^~\\&|A\rOBX|1\rOBX|2\rOBX|3\r",
			Path{Segment: "OBX", SegmentOccurrence: 2, Field: 1}, "OBX[2]-1"},
		{"occurrence hidden when unique", "MSH|^~\\&|A\rPID|1\rOBX|1\rOBX|2\r",
			Path{Segment: "PID", Field: 1}, "PID-1"},
		{"repetition shown when repeated", "MSH|^~\\&|A\rPID|1||A^B~C^D\r",
			Path{Segment: "PID", Field: 3, Repetition: 2, Component: 1}, "PID-3(2).1"},
		{"repetition hidden when single", "MSH|^~\\&|A\rPID|1||C^D\r",
			Path{Segment: "PID", Field: 3, Component: 1}, "PID-3.1"},
		{"unsplit field collapses", "MSH|^~\\&|A\rPID|1|||||||F\r",
			Path{Segment: "PID", Field: 8, Component: 1, Subcomponent: 1}, "PID-8"},
		{"subcomponent under unsplit component keeps .1", "MSH|^~\\&|A\rZB1|A&B\r",
			Path{Segment: "ZB1", Field: 1, Component: 1, Subcomponent: 2}, "ZB1-1.1.2"},
		{"subcomponent under split component", "MSH|^~\\&|A\rZB1|X^A&B\r",
			Path{Segment: "ZB1", Field: 1, Component: 2, Subcomponent: 2}, "ZB1-1.2.2"},
		{"single subcomponent collapses", "MSH|^~\\&|A\rZB1|X^A\r",
			Path{Segment: "ZB1", Field: 1, Component: 2, Subcomponent: 1}, "ZB1-1.2"},
		{"segment only", "MSH|^~\\&|A\rPID|1\r", Path{Segment: "PID"}, "PID"},
		{"segment only with occurrence", "MSH|^~\\&|A\rNTE|1\rNTE|2\r",
			Path{Segment: "NTE", SegmentOccurrence: 2}, "NTE[2]"},
		{"header delimiter field", "MSH|^~\\&|A\r", Path{Segment: "MSH", Field: 2}, "MSH-2"},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			m := Parse([]byte(tc.Message))
			matches := m.Resolve(tc.Path)
			if len(matches) != 1 {
				t.Fatalf("%s resolved to %d matches", tc.Path, len(matches))
			}
			match := matches[0]
			if got := match.Path().String(); got != tc.Want {
				t.Errorf("Match.Path() = %q, want %q", got, tc.Want)
			}
			// Build the equivalent Hit from the match's concrete position
			// rather than hit-testing, so the comparison always runs even
			// for whole-field and whole-segment matches.
			hit := Hit{
				Span:              match.Span,
				Segment:           match.Segment,
				SegmentID:         m.SegmentID(m.Segments[match.Segment-1]),
				SegmentOccurrence: match.SegmentOccurrence,
				Field:             match.Field,
				Repetition:        match.Repetition,
				Component:         match.Component,
				Subcomponent:      match.Subcomponent,
			}
			if got := m.PathOf(hit).String(); got != tc.Want {
				t.Errorf("PathOf(hit) = %q, want %q", got, tc.Want)
			}
		})
	}
}

func TestMatchPathReparses(t *testing.T) {
	m := Parse(corpusFixture(t, "vxu_v04.hl7"))
	for _, tc := range acceptedPaths {
		p, _ := ParsePath(tc.Input)
		// Substitute a segment the fixture has so most forms actually match.
		if m.Segment(p.Segment) == nil {
			p.Segment = "PID"
		}
		for _, match := range m.Resolve(p) {
			rendered := match.Path().String()
			again, err := ParsePath(rendered)
			if err != nil {
				t.Errorf("%s: rendered %q does not parse: %v", tc.Input, rendered, err)
				continue
			}
			if again != match.Path() {
				t.Errorf("%s: %q re-parsed to %+v", tc.Input, rendered, again)
			}
		}
	}
}

func TestZeroMatchPath(t *testing.T) {
	if got := (Match{}).Path(); got != (Path{}) {
		t.Errorf("zero Match renders %+v", got)
	}
	m := Parse([]byte("MSH|^~\\&|A\r"))
	if got := m.PathOf(Hit{Segment: 5}); got != (Path{}) {
		t.Errorf("foreign hit renders %+v", got)
	}
}
