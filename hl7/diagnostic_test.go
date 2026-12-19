package hl7

import "testing"

func TestDiagnosticKinds(t *testing.T) {
	var zero DiagnosticKind
	if zero != "" {
		t.Errorf("zero value DiagnosticKind = %q, want empty", zero)
	}
	if zero == DiagnosticEmptyInput {
		t.Error("the zero value must not collide with a defined kind")
	}

	tests := []struct {
		kind DiagnosticKind
		want string
	}{
		{DiagnosticEmptyInput, "emptyInput"},
		{DiagnosticMissingHeaderSegment, "missingHeaderSegment"},
		{DiagnosticIncompleteEncodingCharacters, "incompleteEncodingCharacters"},
		{DiagnosticUnusualSegmentIdentifier, "unusualSegmentIdentifier"},
		{DiagnosticTruncatedSegment, "truncatedSegment"},
		{DiagnosticUnknownVersion, "unknownVersion"},
	}
	seen := map[string]bool{}
	for _, tc := range tests {
		t.Run(tc.want, func(t *testing.T) {
			if got := string(tc.kind); got != tc.want {
				t.Errorf("string form = %q, want %q", got, tc.want)
			}
			if seen[tc.want] {
				t.Errorf("kind %q is declared twice", tc.want)
			}
			seen[tc.want] = true
		})
	}
	if len(seen) != 6 {
		t.Errorf("covered %d kinds, want 6", len(seen))
	}
}

func TestDiagnosticString(t *testing.T) {
	unlocated := Diagnostic{Kind: DiagnosticEmptyInput, Message: "The input contains no content."}
	if got, want := unlocated.String(), "emptyInput: The input contains no content."; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if unlocated.Span != nil {
		t.Error("an unlocated diagnostic must carry a nil span")
	}

	located := Diagnostic{
		Kind:    DiagnosticTruncatedSegment,
		Message: "Segment PID has no fields.",
		Span:    &Span{Start: 3, End: 6},
	}
	if got, want := located.String(), "truncatedSegment [3,6): Segment PID has no fields."; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
