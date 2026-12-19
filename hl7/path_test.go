package hl7

import (
	"strings"
	"testing"
)

// parseMessage builds a message from a literal and returns it with a helper
// that decodes a match's value, so resolve tables stay terse.
func parseMessage(t testing.TB, literal string) (*Message, func(Match) string) {
	t.Helper()
	m := Parse([]byte(literal))
	return m, func(match Match) string { return m.Value(match.Span) }
}

// acceptedPaths is every grammar form with its parsed value; the string must
// round-trip through String exactly.
var acceptedPaths = []struct {
	Input string
	Want  Path
}{
	{"PID", Path{Segment: "PID"}},
	{"OBX[2]", Path{Segment: "OBX", SegmentOccurrence: 2}},
	{"OBX[*]", Path{Segment: "OBX", SegmentOccurrence: All}},
	{"PID-5", Path{Segment: "PID", Field: 5}},
	{"PID-5.1", Path{Segment: "PID", Field: 5, Component: 1}},
	{"PID-3.4.2", Path{Segment: "PID", Field: 3, Component: 4, Subcomponent: 2}},
	{"PID-3(2).4", Path{Segment: "PID", Field: 3, Repetition: 2, Component: 4}},
	{"PID-3(*).1", Path{Segment: "PID", Field: 3, Repetition: All, Component: 1}},
	{"PID-3(2)", Path{Segment: "PID", Field: 3, Repetition: 2}},
	{"OBX[2]-3.1", Path{Segment: "OBX", SegmentOccurrence: 2, Field: 3, Component: 1}},
	{"OBX[*]-3.1", Path{Segment: "OBX", SegmentOccurrence: All, Field: 3, Component: 1}},
	{"OBX[*]-5(*).1.1", Path{Segment: "OBX", SegmentOccurrence: All, Field: 5, Repetition: All, Component: 1, Subcomponent: 1}},
	{"ZIS-1", Path{Segment: "ZIS", Field: 1}},
	{"zpd-2", Path{Segment: "zpd", Field: 2}},
	{"MSH-12", Path{Segment: "MSH", Field: 12}},
	{"Z_Ä-1", Path{Segment: "Z_Ä", Field: 1}},
}

func TestParsePathAccepts(t *testing.T) {
	for _, tc := range acceptedPaths {
		t.Run(tc.Input, func(t *testing.T) {
			got, err := ParsePath(tc.Input)
			if err != nil {
				t.Fatalf("ParsePath(%q) error: %v", tc.Input, err)
			}
			if got != tc.Want {
				t.Fatalf("ParsePath(%q) = %+v, want %+v", tc.Input, got, tc.Want)
			}
			if s := got.String(); s != tc.Input {
				t.Fatalf("String() = %q, want %q", s, tc.Input)
			}
		})
	}
}

func TestPathString(t *testing.T) {
	for _, tc := range acceptedPaths {
		if got := tc.Want.String(); got != tc.Input {
			t.Errorf("%+v.String() = %q, want %q", tc.Want, got, tc.Input)
		}
	}
}

func TestParsePathRejects(t *testing.T) {
	rejected := []struct {
		Input  string
		Offset string // substring the error must contain
	}{
		{"", "offset 0"},
		{"-5", "offset 0"},
		{"PID-", "offset 4"},
		{"PID-0", "offset 4"},
		{"PID-05", "offset 4"},
		{"PID-5.0", "offset 6"},
		{"PID[0]-5", "offset 4"},
		{"PID-5(0)", "offset 6"},
		{"PID-5.*", "offset 6"},
		{"PID-5.1.*", "offset 8"},
		{"PID-5.1.2.3", "offset 9"},
		{"PID 5", "offset 3"},
		{" PID-5", "offset 0"},
		{"PID-5 ", "offset 5"},
		{"PID-a", "offset 4"},
		{"PID[2", "offset 5"},
		{"PID-5(2", "offset 7"},
		{"PID-5.1(2)", "offset 7"},
		{"PID[]", "offset 4"},
		{"PID-()", "offset 4"},
		{"PID.1", "offset 3"},
		{"PID[2].3", "offset 6"},
		{"PID-5..1", "offset 6"},
		{"PID-5(2)(3)", "offset 8"},
		{"PID[2][3]", "offset 6"},
		{"PID-99999999999999999999", "offset 4"},
	}
	for _, tc := range rejected {
		t.Run(tc.Input, func(t *testing.T) {
			got, err := ParsePath(tc.Input)
			if err == nil {
				t.Fatalf("ParsePath(%q) = %+v, want error", tc.Input, got)
			}
			if got != (Path{}) {
				t.Errorf("ParsePath(%q) returned %+v alongside the error, want zero Path", tc.Input, got)
			}
			if !strings.Contains(err.Error(), tc.Offset) {
				t.Errorf("error %q does not mention %q", err, tc.Offset)
			}
			if !strings.Contains(err.Error(), strings.TrimSpace(tc.Input)) && tc.Input != "" {
				t.Errorf("error %q does not quote the input", err)
			}
		})
	}
}

func TestParsePathRoundTrip(t *testing.T) {
	for _, tc := range acceptedPaths {
		p, err := ParsePath(tc.Input)
		if err != nil {
			t.Fatal(err)
		}
		again, err := ParsePath(p.String())
		if err != nil {
			t.Fatalf("re-parsing %q: %v", p.String(), err)
		}
		if again != p {
			t.Errorf("round-trip of %q changed the path: %+v vs %+v", tc.Input, again, p)
		}
	}
}

// FuzzParsePath holds the exactness guarantee: any input either errors or
// renders back to itself and re-parses equal.
func FuzzParsePath(f *testing.F) {
	for _, tc := range acceptedPaths {
		f.Add(tc.Input)
	}
	f.Add("PID-5.*")
	f.Add("")
	f.Fuzz(func(t *testing.T, input string) {
		p, err := ParsePath(input)
		if err != nil {
			if p != (Path{}) {
				t.Fatalf("error with non-zero path %+v", p)
			}
			return
		}
		if p.String() != input {
			t.Fatalf("ParsePath(%q).String() = %q", input, p.String())
		}
		again, err := ParsePath(p.String())
		if err != nil || again != p {
			t.Fatalf("re-parse of %q: %+v, %v", p.String(), again, err)
		}
	})
}
