package hl7

import "testing"

func TestHitAt(t *testing.T) {
	// Offsets:      0123 4567 8 901  2 3456 789 01234 5
	src := []byte("MSH|^~\\&|APP\rPID|1||X^Y&Z\r")
	m := Parse(src)

	tests := []struct {
		name     string
		offset   int
		found    bool
		id       string
		field    int
		rep      int
		comp     int
		sub      int
		wantText string
	}{
		{
			name: "inside a subcomponent", offset: 24, found: true,
			id: "PID", field: 3, rep: 1, comp: 2, sub: 2, wantText: "Z",
		},
		{
			name: "first subcomponent of the first component", offset: 20, found: true,
			id: "PID", field: 3, rep: 1, comp: 1, sub: 1, wantText: "X",
		},
		{
			// A subcomponent separator belongs to the component it divides.
			name: "on a subcomponent separator", offset: 23, found: true,
			id: "PID", field: 3, rep: 1, comp: 2, wantText: "Y&Z",
		},
		{
			// A component separator belongs to the repetition.
			name: "on a component separator", offset: 21, found: true,
			id: "PID", field: 3, rep: 1, wantText: "X^Y&Z",
		},
		{
			// An empty field is hittable at its start, or it could never be
			// selected in order to be filled in.
			name: "on an empty field", offset: 19, found: true,
			id: "PID", field: 2, rep: 1, comp: 1, sub: 1, wantText: "",
		},
		{
			// A field separator belongs to the segment, not to a field.
			name: "on a field separator", offset: 16, found: true,
			id: "PID", wantText: "PID|1||X^Y&Z",
		},
		{
			name: "inside the segment identifier", offset: 14, found: true,
			id: "PID", wantText: "PID|1||X^Y&Z",
		},
		{
			name: "in the header segment", offset: 10, found: true,
			id: "MSH", field: 3, rep: 1, comp: 1, sub: 1, wantText: "APP",
		},
		{
			// MSH-1 and MSH-2 are not decomposed, so the offset stops at the
			// field.
			name: "on the field separator field", offset: 3, found: true,
			id: "MSH", field: 1, wantText: "|",
		},
		{"on a segment terminator", 12, false, "", 0, 0, 0, 0, ""},
		{"on the trailing terminator", 25, false, "", 0, 0, 0, 0, ""},
		{"past the end of the source", len(src) + 5, false, "", 0, 0, 0, 0, ""},
		{"at the length of the source", len(src), false, "", 0, 0, 0, 0, ""},
		{"negative", -1, false, "", 0, 0, 0, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hit, ok := m.HitAt(tc.offset)
			if ok != tc.found {
				t.Fatalf("HitAt(%d) found = %v, want %v", tc.offset, ok, tc.found)
			}
			if !ok {
				if hit != (Hit{}) {
					t.Errorf("a missed hit should be the zero value, got %+v", hit)
				}
				return
			}
			if hit.SegmentID != tc.id {
				t.Errorf("SegmentID = %q, want %q", hit.SegmentID, tc.id)
			}
			if hit.Field != tc.field || hit.Repetition != tc.rep ||
				hit.Component != tc.comp || hit.Subcomponent != tc.sub {
				t.Errorf("indices = %d/%d/%d/%d, want %d/%d/%d/%d",
					hit.Field, hit.Repetition, hit.Component, hit.Subcomponent,
					tc.field, tc.rep, tc.comp, tc.sub)
			}
			if got := string(m.Raw(hit.Span)); got != tc.wantText {
				t.Errorf("hit text = %q, want %q", got, tc.wantText)
			}
			if !hit.Span.HitContains(tc.offset) {
				t.Errorf("hit span %+v does not contain offset %d", hit.Span, tc.offset)
			}
		})
	}
}

func TestHitAtReportsSegmentPosition(t *testing.T) {
	m := Parse(corpusFixture(t, "oru_r01.hl7"))
	var secondOBX *Segment
	for i := range m.Segments {
		if m.SegmentID(m.Segments[i]) == "OBX" && m.Segments[i].Occurrence == 2 {
			secondOBX = &m.Segments[i]
			break
		}
	}
	if secondOBX == nil {
		t.Fatal("fixture has no second OBX")
	}
	hit, ok := m.HitAt(secondOBX.Span.Start)
	if !ok {
		t.Fatal("the start of a segment must resolve")
	}
	if hit.SegmentID != "OBX" || hit.SegmentOccurrence != 2 {
		t.Errorf("hit = %s[%d], want OBX[2]", hit.SegmentID, hit.SegmentOccurrence)
	}
	if m.Segments[hit.Segment-1].Span != secondOBX.Span {
		t.Error("Segment must be the 1-based position in Message.Segments")
	}
}
