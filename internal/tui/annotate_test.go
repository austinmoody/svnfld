package tui

import (
	"testing"
)

func TestAnnotate(t *testing.T) {
	d := dict(t, "2.5.1")
	tests := []struct {
		name        string
		seg         string
		pos         position
		wantSeg     string
		wantName    string
		wantType    string
		wantOpt     string
		wantRepeat  string
		wantLength  string
		wantTable   string
		wantExpands bool
	}{
		{name: "PID-5.1", seg: "PID", pos: position{Segment: 1, Field: 5, Repetition: 1, Component: 1},
			wantSeg: "Patient Identification", wantName: "Family Name", wantType: "FN", wantOpt: "O — Optional",
			wantRepeat: "does not repeat", wantLength: "194", wantTable: "none", wantExpands: true},
		{name: "PID-5 composite", seg: "PID", pos: position{Segment: 1, Field: 5},
			wantSeg: "Patient Identification", wantName: "Patient Name", wantType: "XPN", wantOpt: "R — Required",
			wantRepeat: "unbounded", wantLength: "250", wantTable: "none", wantExpands: true},
		{name: "PID-8 with table", seg: "PID", pos: position{Segment: 1, Field: 8},
			wantSeg: "Patient Identification", wantName: "Administrative Sex", wantType: "IS", wantOpt: "O — Optional",
			wantRepeat: "does not repeat", wantLength: "1", wantTable: "0001 Administrative Sex"},
		{name: "PID-5.1.1 subcomponent", seg: "PID", pos: position{Segment: 1, Field: 5, Repetition: 1, Component: 1, Subcomponent: 1},
			wantSeg: "Patient Identification", wantName: "Surname", wantType: "ST", wantOpt: "R — Required",
			wantRepeat: "does not repeat", wantLength: "50", wantTable: "none"},
		{name: "ZPD-3 unknown segment", seg: "ZPD", pos: position{Segment: 1, Field: 3},
			wantSeg: unknown, wantName: unknown, wantType: unknown, wantOpt: unknown, wantRepeat: unknown, wantLength: unknown, wantTable: unknown},
		{name: "field past the dictionary", seg: "PID", pos: position{Segment: 1, Field: 99},
			wantSeg: "Patient Identification", wantName: unknown, wantType: unknown, wantOpt: unknown, wantRepeat: unknown, wantLength: unknown, wantTable: unknown},
		{name: "component past the type", seg: "PID", pos: position{Segment: 1, Field: 8, Repetition: 1, Component: 3},
			wantSeg: "Patient Identification", wantName: unknown, wantType: unknown, wantOpt: unknown, wantRepeat: "does not repeat", wantLength: unknown, wantTable: unknown},
		{name: "segment only", seg: "PID", pos: position{Segment: 1},
			wantSeg: "Patient Identification", wantName: unknown, wantType: unknown, wantOpt: unknown, wantRepeat: unknown, wantLength: unknown, wantTable: unknown},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := annotate(d, tc.seg, tc.pos)
			check := func(what, got, want string) {
				if got != want {
					t.Errorf("%s = %q, want %q", what, got, want)
				}
			}
			check("segment", in.segmentLabel(), tc.wantSeg)
			check("name", in.elemName(), tc.wantName)
			check("type", in.elemType(), tc.wantType)
			check("optionality", in.optionalityLabel(), tc.wantOpt)
			check("repeat", in.repeatLabel(tc.pos), tc.wantRepeat)
			check("length", in.lengthLabel(), tc.wantLength)
			check("table", in.tableLabel(), tc.wantTable)
			if (in.expansionOK && len(in.expansion.Components) > 0) != tc.wantExpands {
				t.Errorf("expands = %v, want %v", in.expansionOK, tc.wantExpands)
			}
		})
	}
}

func TestAnnotateVersionsDiffer(t *testing.T) {
	// PID-5 is XPN in 2.5.1 and in 2.3; but XPN's components differ (2.3 has
	// no "Professional Suffix", added in 2.5).
	old := annotate(dict(t, "2.3"), "PID", position{Segment: 1, Field: 5})
	cur := annotate(dict(t, "2.5.1"), "PID", position{Segment: 1, Field: 5})
	if !old.expansionOK || !cur.expansionOK {
		t.Fatal("XPN missing")
	}
	if len(old.expansion.Components) >= len(cur.expansion.Components) {
		t.Errorf("XPN components 2.3 = %d, 2.5.1 = %d; expected growth", len(old.expansion.Components), len(cur.expansion.Components))
	}
	// A field 2.3 does not define but 2.5.1 does.
	seg23, _ := dict(t, "2.3").Segment("PID")
	seg251, _ := dict(t, "2.5.1").Segment("PID")
	if len(seg23.Fields) >= len(seg251.Fields) {
		t.Fatalf("PID fields 2.3 = %d, 2.5.1 = %d", len(seg23.Fields), len(seg251.Fields))
	}
	n := len(seg251.Fields)
	if annotate(dict(t, "2.3"), "PID", position{Segment: 1, Field: n}).elemName() != unknown {
		t.Errorf("PID-%d should be unknown in 2.3", n)
	}
	if annotate(dict(t, "2.5.1"), "PID", position{Segment: 1, Field: n}).elemName() == unknown {
		t.Errorf("PID-%d should be known in 2.5.1", n)
	}
}
