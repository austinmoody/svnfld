package hl7

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
)

// Edit is one splice over a message's source: the bytes in Span are replaced
// by Replacement. An empty Span inserts Replacement at Span.Start; an empty
// Replacement deletes the span. Edits are byte ranges, not elements — the
// package does not require them to align with element boundaries, which is
// what lets a single edit delete a whole segment or rewrite a header. The
// price is that a raw Replacement containing a delimiter changes the
// message's structure; [Message.SetValue] builds an Edit that cannot.
//
// A Span is only meaningful against the message it came from. Edits are
// applied with [Message.Apply] or [Message.Commit].
type Edit struct {
	// Span is the range of the source to replace.
	Span Span
	// Replacement is the bytes to put in its place.
	Replacement []byte
}

// Errors returned when an edit set cannot be applied or a value edit cannot
// be built. They are wrapped with detail; test for them with [errors.Is].
var (
	// ErrEditOutOfRange is returned by [Message.Apply] and [Message.Commit]
	// when an edit's span starts before the source, ends past it, or has its
	// end before its start.
	ErrEditOutOfRange = errors.New("edit span out of range")
	// ErrEditConflict is returned by [Message.Apply] and [Message.Commit]
	// when two edits overlap by at least one byte, or when two edits share a
	// start offset and either is an insertion, since their order would then
	// be ambiguous. Adjacent edits do not conflict.
	ErrEditConflict = errors.New("edits conflict")
	// ErrEditDelimiterField is returned by [Message.SetValue] when the span
	// covers or lies inside field 1 or 2 of MSH, FHS, or BHS — the fields
	// that define the delimiters every other value is encoded against.
	ErrEditDelimiterField = errors.New("value edit targets a delimiter-defining field")
	// ErrEditUnencodable is returned by [Message.SetValue] when the text
	// cannot be encoded without changing structure: it contains a segment
	// terminator, or it contains a delimiter and the message declared no
	// escape character to protect it with.
	ErrEditUnencodable = errors.New("value cannot be encoded")
)

// Apply returns the source with the edits applied, leaving the message
// itself untouched. Every byte outside the edited spans is copied verbatim
// and each span is replaced by its replacement; edits are applied in source
// order whatever order they are supplied in. The result is a fresh slice
// that does not alias [Message.Source].
//
// Apply fails, producing no output, when any span is out of range
// ([ErrEditOutOfRange]) or two edits conflict ([ErrEditConflict]); the error
// names the offending edit by its position in edits. This is caller misuse,
// not bad message content, and is the one error the package returns.
func (m *Message) Apply(edits ...Edit) ([]byte, error) {
	ordered, err := m.orderEdits(edits)
	if err != nil {
		return nil, err
	}
	size := len(m.Source)
	for _, e := range ordered {
		size += len(e.Replacement) - e.Span.Len()
	}
	out := make([]byte, 0, size)
	cursor := 0
	for _, e := range ordered {
		out = append(out, m.Source[cursor:e.Span.Start]...)
		out = append(out, e.Replacement...)
		cursor = e.Span.End
	}
	return append(out, m.Source[cursor:]...), nil
}

// Commit applies the edits and parses the result, returning a new message
// whose tree, delimiters, and diagnostics describe the edited bytes. The
// receiver is not modified. Spans taken from the receiver are not valid
// against the returned message; resolve paths again instead.
//
// Parsing never fails, so Commit fails only when [Message.Apply] would.
func (m *Message) Commit(edits ...Edit) (*Message, error) {
	out, err := m.Apply(edits...)
	if err != nil {
		return nil, err
	}
	return Parse(out), nil
}

// indexedEdit pairs an edit with its position in the caller's list, so
// errors can name it after sorting.
type indexedEdit struct {
	Edit
	index int
}

// orderEdits validates the edits and returns them sorted by span, as a copy.
func (m *Message) orderEdits(edits []Edit) ([]indexedEdit, error) {
	ordered := make([]indexedEdit, len(edits))
	for i, e := range edits {
		if e.Span.Start < 0 || e.Span.End > len(m.Source) || e.Span.End < e.Span.Start {
			return nil, fmt.Errorf("hl7: edit %d span %+v in %d bytes: %w", i, e.Span, len(m.Source), ErrEditOutOfRange)
		}
		ordered[i] = indexedEdit{Edit: e, index: i}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i].Span, ordered[j].Span
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		return a.End < b.End
	})
	for i := 1; i < len(ordered); i++ {
		prev, cur := ordered[i-1], ordered[i]
		overlap := cur.Span.Start < prev.Span.End
		sameInsertion := cur.Span.Start == prev.Span.Start && (prev.Span.IsEmpty() || cur.Span.IsEmpty())
		if overlap || sameInsertion {
			return nil, fmt.Errorf("hl7: edit %d span %+v conflicts with edit %d span %+v: %w",
				cur.index, cur.Span, prev.index, prev.Span, ErrEditConflict)
		}
	}
	return ordered, nil
}

// SetValue builds an edit that gives the element at span the decoded text
// value, encoding the text against the message's own delimiters so that
// delimiter characters in it become escape sequences rather than structure.
// The span is typically one handed out by [Message.Resolve], [Message.HitAt],
// or [Message.Leaves]; an empty span fills an empty element.
//
// SetValue refuses, returning the zero Edit, when the span covers or lies
// inside MSH-1, MSH-2, or the FHS and BHS equivalents
// ([ErrEditDelimiterField]); when the text contains a carriage return or
// line feed ([ErrEditUnencodable]), for which HL7 has no delimiter-level
// escape; or when the message declared no escape character and the text
// contains a declared delimiter ([ErrEditUnencodable]).
func (m *Message) SetValue(span Span, text string) (Edit, error) {
	if m.inDelimiterField(span) {
		return Edit{}, fmt.Errorf("hl7: span %+v: %w", span, ErrEditDelimiterField)
	}
	if bytes.ContainsAny([]byte(text), "\r\n") {
		return Edit{}, fmt.Errorf("hl7: text contains a segment terminator: %w", ErrEditUnencodable)
	}
	if !m.Delimiters.Escape.Present && bytes.ContainsAny([]byte(text), m.declaredDelimiters()) {
		return Edit{}, fmt.Errorf("hl7: text contains a delimiter and the message has no escape character: %w", ErrEditUnencodable)
	}
	return Edit{Span: span, Replacement: []byte(m.Delimiters.Encode(text))}, nil
}

// inDelimiterField reports whether span intersects, or sits inside, field 1
// or 2 of a header segment.
func (m *Message) inDelimiterField(span Span) bool {
	for i := range m.Segments {
		segment := &m.Segments[i]
		if !isHeaderSegment(m.Raw(segment.ID)) {
			continue
		}
		for _, field := range segment.Fields {
			if field.Number > 2 {
				break
			}
			if field.Number >= 1 && intersects(span, field.Span) {
				return true
			}
		}
	}
	return false
}

// intersects reports whether two spans share a byte, or whether an empty
// span sits strictly inside — or on either edge of — the other. An empty
// span on an edge counts because an insertion there extends the field.
func intersects(a, b Span) bool {
	if a.IsEmpty() {
		return a.Start >= b.Start && a.Start <= b.End
	}
	if b.IsEmpty() {
		return b.Start >= a.Start && b.Start <= a.End
	}
	return a.Start < b.End && b.Start < a.End
}

// isHeaderSegment reports whether id names a segment whose fields 1 and 2
// declare delimiters.
func isHeaderSegment(id []byte) bool {
	return bytes.Equal(id, []byte("MSH")) || bytes.Equal(id, []byte("FHS")) || bytes.Equal(id, []byte("BHS"))
}

// declaredDelimiters returns the delimiter bytes the message declared, for
// checking text that cannot be escaped.
func (m *Message) declaredDelimiters() string {
	d := m.Delimiters
	out := []byte{d.Field}
	for _, b := range []OptionalByte{d.Component, d.Repetition, d.Subcomponent} {
		if b.Present {
			out = append(out, b.Byte)
		}
	}
	return string(out)
}
