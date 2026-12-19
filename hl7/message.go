package hl7

import "bytes"

// Message is a parsed HL7v2 message: a lossless view over the bytes it was
// parsed from. It holds those bytes unmodified and describes their structure
// as a tree of spans, so serializing an unmodified message returns its input
// exactly.
//
// Construct one with [Parse]; the zero value is not useful.
type Message struct {
	// Source is the input, byte for byte. It is aliased, not copied, and
	// nothing in this package writes to it — callers must not either, because
	// every span in the message indexes it.
	Source []byte
	// Delimiters are the encoding characters this message was decomposed
	// with, read from its own header segment.
	Delimiters Delimiters
	// Segments are the message's segments in source order.
	Segments []Segment
	// Diagnostics are the structural anomalies noticed while parsing, in the
	// order they were noticed. Parsing never fails, so this is where anything
	// the parser could not make sense of ends up.
	Diagnostics []Diagnostic
}

// Segment is one line of a message.
type Segment struct {
	// Span covers the segment's bytes, excluding its line terminator.
	Span Span
	// ID is the span of the identifier token — conventionally three
	// alphanumeric characters, but whatever the input held. Read its text
	// with [Message.SegmentID].
	ID Span
	// Occurrence is the 1-based position of this segment among the segments
	// sharing its identifier, in message order.
	Occurrence int
	// Fields are the segment's fields in source order, each carrying its HL7
	// field number. Fields exist only for tokens actually present in the
	// source: a segment ending at PID-5 has no PID-6.
	Fields []Field
}

// Field is one field of a segment.
type Field struct {
	// Span covers the field's bytes, excluding the surrounding separators.
	Span Span
	// Number is the HL7 field number, so PID-3 is Number 3 regardless of how
	// many empty fields precede it.
	Number int
	// Repetitions are the field's repetitions, always at least one for a
	// decomposed field. It is empty for MSH-1 and MSH-2 (and the FHS and BHS
	// equivalents), whose values are the delimiters themselves.
	Repetitions []Repetition
}

// Repetition is one repetition of a field.
type Repetition struct {
	// Span covers the repetition's bytes.
	Span Span
	// Components are the repetition's components, always at least one.
	Components []Component
}

// Component is one component of a repetition.
type Component struct {
	// Span covers the component's bytes.
	Span Span
	// Subcomponents are the component's subcomponents, always at least one.
	Subcomponents []Subcomponent
}

// Subcomponent is one subcomponent of a component, the deepest level of
// decomposition.
type Subcomponent struct {
	// Span covers the subcomponent's bytes.
	Span Span
}

// Serialize returns the message's bytes. Nothing in this package mutates a
// message, so this is exactly the input [Parse] was given — the round-trip is
// byte-identical by construction. The returned slice aliases [Message.Source]
// and must not be modified. For the bytes of an edited message, use
// [Message.Apply].
func (m *Message) Serialize() []byte { return m.Source }

// Raw returns the span's bytes without copying them. The result aliases
// [Message.Source]: it must not be modified, and callers wanting an owned
// copy should clone it. Spans outside the source are clamped, so a stale or
// foreign span yields fewer bytes rather than a panic.
func (m *Message) Raw(span Span) []byte {
	start, end := m.clamp(span)
	return m.Source[start:end]
}

// clamp confines a span to the source bytes, returning a valid, ordered pair
// of indices for any input.
func (m *Message) clamp(span Span) (start, end int) {
	start = min(max(span.Start, 0), len(m.Source))
	end = min(max(span.End, 0), len(m.Source))
	if end < start {
		end = start
	}
	return start, end
}

// SegmentID returns the text of a segment's identifier.
func (m *Message) SegmentID(segment Segment) string {
	return string(m.Raw(segment.ID))
}

// Segment returns the first segment with the given identifier, or nil when
// the message has none. The returned pointer refers into [Message.Segments].
func (m *Message) Segment(id string) *Segment {
	for i := range m.Segments {
		if bytes.Equal(m.Raw(m.Segments[i].ID), []byte(id)) {
			return &m.Segments[i]
		}
	}
	return nil
}

// Field returns the field with the given HL7 field number, or nil when the
// segment does not reach that far. The returned pointer refers into
// [Segment.Fields].
func (s *Segment) Field(number int) *Field {
	for i := range s.Fields {
		if s.Fields[i].Number == number {
			return &s.Fields[i]
		}
	}
	return nil
}
