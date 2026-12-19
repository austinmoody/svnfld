package hl7

import "testing"

// leafCase is one expected leaf: its decoded value and its positions.
type leafCase struct {
	Value                                      string
	Field, Repetition, Component, Subcomponent int
}

func TestLeaves(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		segment string // leaves are filtered to this segment
		want    []leafCase
	}{
		{
			name:    "unsplit field is one leaf",
			input:   "MSH|^~\\&|A\rPID|1||X||N^M|20000101|F",
			segment: "PID",
			want: []leafCase{
				{"1", 1, 0, 0, 0},
				{"", 2, 0, 0, 0},
				{"X", 3, 0, 0, 0},
				{"", 4, 0, 0, 0},
				{"N", 5, 1, 1, 0},
				{"M", 5, 1, 2, 0},
				{"20000101", 6, 0, 0, 0},
				{"F", 7, 0, 0, 0},
			},
		},
		{
			name:    "subcomponents are leaves",
			input:   "MSH|^~\\&|A\rZZZ|A&B",
			segment: "ZZZ",
			want: []leafCase{
				{"A", 1, 1, 1, 1},
				{"B", 1, 1, 1, 2},
			},
		},
		{
			name:    "subcomponent inside a split component",
			input:   "MSH|^~\\&|A\rZZZ|X^A&B",
			segment: "ZZZ",
			want: []leafCase{
				{"X", 1, 1, 1, 0},
				{"A", 1, 1, 2, 1},
				{"B", 1, 1, 2, 2},
			},
		},
		{
			name:    "repetitions",
			input:   "MSH|^~\\&|A\rPID|1||1^^^A~2~3^^^C",
			segment: "PID",
			want: []leafCase{
				{"1", 1, 0, 0, 0},
				{"", 2, 0, 0, 0},
				{"1", 3, 1, 1, 0},
				{"", 3, 1, 2, 0},
				{"", 3, 1, 3, 0},
				{"A", 3, 1, 4, 0},
				{"2", 3, 2, 0, 0},
				{"3", 3, 3, 1, 0},
				{"", 3, 3, 2, 0},
				{"", 3, 3, 3, 0},
				{"C", 3, 3, 4, 0},
			},
		},
		{
			name:    "empty leaves are included",
			input:   "MSH|^~\\&|A\rPID|1||||SMITH^^JOHN",
			segment: "PID",
			want: []leafCase{
				{"1", 1, 0, 0, 0},
				{"", 2, 0, 0, 0},
				{"", 3, 0, 0, 0},
				{"", 4, 0, 0, 0},
				{"SMITH", 5, 1, 1, 0},
				{"", 5, 1, 2, 0},
				{"JOHN", 5, 1, 3, 0},
			},
		},
		{
			name:    "header delimiter fields are whole",
			input:   "MSH|^~\\&|APP^SUB|FAC",
			segment: "MSH",
			want: []leafCase{
				{"|", 1, 0, 0, 0},
				{"^~\\&", 2, 0, 0, 0},
				{"APP", 3, 1, 1, 0},
				{"SUB", 3, 1, 2, 0},
				{"FAC", 4, 0, 0, 0},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Parse([]byte(tc.input))
			var got []leafCase
			for _, leaf := range m.Leaves() {
				if m.SegmentID(m.Segments[leaf.Segment-1]) != tc.segment {
					continue
				}
				got = append(got, leafCase{m.Value(leaf.Span), leaf.Field, leaf.Repetition, leaf.Component, leaf.Subcomponent})
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d leaves %+v, want %d %+v", len(got), got, len(tc.want), tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("leaf %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestLeavesPathological(t *testing.T) {
	for _, tc := range pathologicalInputs {
		t.Run(tc.Name, func(t *testing.T) {
			leaves := Parse([]byte(tc.Input)).Leaves()
			if tc.Input == "" && len(leaves) != 0 {
				t.Errorf("empty input yielded %d leaves", len(leaves))
			}
		})
	}
	if got := Parse(nil).Leaves(); got == nil || len(got) != 0 {
		t.Errorf("Parse(nil).Leaves() = %v, want empty non-nil slice", got)
	}
	_ = Parse(binaryGarbage).Leaves()
}
