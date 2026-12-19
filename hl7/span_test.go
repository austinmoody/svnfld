package hl7

import "testing"

func TestSpanLenAndIsEmpty(t *testing.T) {
	tests := []struct {
		name    string
		span    Span
		wantLen int
		empty   bool
	}{
		{"three bytes", Span{Start: 2, End: 5}, 3, false},
		{"one byte", Span{Start: 0, End: 1}, 1, false},
		{"empty at zero", Span{Start: 0, End: 0}, 0, true},
		{"empty between delimiters", Span{Start: 7, End: 7}, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.span.Len(); got != tc.wantLen {
				t.Errorf("Len() = %d, want %d", got, tc.wantLen)
			}
			if got := tc.span.IsEmpty(); got != tc.empty {
				t.Errorf("IsEmpty() = %v, want %v", got, tc.empty)
			}
		})
	}
}

func TestSpanContainsAndHitContains(t *testing.T) {
	tests := []struct {
		name            string
		span            Span
		offset          int
		contains        bool
		hitContains     bool
		containsComment string
	}{
		{name: "before start", span: Span{Start: 2, End: 5}, offset: 1},
		{name: "at start", span: Span{Start: 2, End: 5}, offset: 2, contains: true, hitContains: true},
		{name: "inside", span: Span{Start: 2, End: 5}, offset: 4, contains: true, hitContains: true},
		{name: "at end is exclusive", span: Span{Start: 2, End: 5}, offset: 5},
		{name: "past end", span: Span{Start: 2, End: 5}, offset: 9},
		// An empty field between two delimiters contains no bytes, but a
		// caller must still be able to select it.
		{name: "empty span at its start", span: Span{Start: 7, End: 7}, offset: 7, hitContains: true},
		{name: "empty span before it", span: Span{Start: 7, End: 7}, offset: 6},
		{name: "empty span after it", span: Span{Start: 7, End: 7}, offset: 8},
		{name: "negative offset", span: Span{Start: 0, End: 3}, offset: -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.span.Contains(tc.offset); got != tc.contains {
				t.Errorf("Contains(%d) = %v, want %v", tc.offset, got, tc.contains)
			}
			if got := tc.span.HitContains(tc.offset); got != tc.hitContains {
				t.Errorf("HitContains(%d) = %v, want %v", tc.offset, got, tc.hitContains)
			}
		})
	}
}
