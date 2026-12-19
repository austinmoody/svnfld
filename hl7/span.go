package hl7

// Span is a half-open range of byte offsets into a message's source bytes:
// Start is inclusive, End is exclusive, so source[Start:End] is the span's
// content. Offsets are absolute — they index [Message.Source] itself, not the
// enclosing segment or field — which makes hit-testing a comparison and makes
// an edit expressible as a span plus replacement bytes.
//
// A span is only meaningful against the message that produced it. Applied to
// another message it silently reads the wrong bytes.
type Span struct {
	// Start is the first byte offset the span covers.
	Start int
	// End is the offset just past the last byte the span covers.
	End int
}

// Len is the number of bytes the span covers. It is zero for an empty span
// and never negative for spans the parser produces.
func (s Span) Len() int { return s.End - s.Start }

// IsEmpty reports whether the span covers no bytes, as an empty field between
// two delimiters does.
func (s Span) IsEmpty() bool { return s.End <= s.Start }

// Contains reports whether offset falls inside the span under ordinary
// half-open semantics. An empty span contains nothing.
func (s Span) Contains(offset int) bool {
	return offset >= s.Start && offset < s.End
}

// HitContains is the hit-testing variant of [Span.Contains]: an empty span is
// hit when the offset sits exactly on it. Without that rule an empty field
// between two delimiters could never be selected, and selecting one is how a
// caller navigates to a field in order to fill it in.
func (s Span) HitContains(offset int) bool {
	return s.Contains(offset) || (s.IsEmpty() && offset == s.Start)
}
