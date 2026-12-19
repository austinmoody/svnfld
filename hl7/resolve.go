package hl7

import "bytes"

// Match is one element a [Path] resolved to: its span plus its fully concrete
// position in the tree. Every index is 1-based and counts every child at its
// level, including lone children of levels that never split; an index is
// zero when the path stopped above that level. This is the same convention
// as [Hit].
type Match struct {
	// Span covers the matched element.
	Span Span
	// Segment is the 1-based position of the segment in [Message.Segments].
	Segment int
	// SegmentOccurrence is the segment's 1-based occurrence among segments
	// sharing its identifier.
	SegmentOccurrence int
	// Field is the HL7 field number, or zero for a whole-segment match.
	Field int
	// Repetition is the 1-based repetition within the field, or zero.
	Repetition int
	// Component is the 1-based component within the repetition, or zero.
	Component int
	// Subcomponent is the 1-based subcomponent within the component, or zero.
	Subcomponent int

	// message is the message the match came from, so Path can consult the
	// tree for collapse. It keeps the message alive for as long as the match
	// is; matches are meant to be short-lived.
	message *Message
}

// Path renders the match's position canonically against its message,
// applying the collapse rules of [Message.PathOf]. Resolving the result
// returns this match again.
func (m Match) Path() Path {
	if m.message == nil {
		return Path{}
	}
	return m.message.renderPosition(m.Segment, m.Field, m.Repetition, m.Component, m.Subcomponent)
}

// Resolve returns every element the path addresses, in message order:
// by segment occurrence, then field repetition. It is purely structural —
// it consults no dictionary and only finds what the message contains — and
// it never fails: a path naming a level the message lacks returns no matches.
//
// A zero occurrence or repetition selects the first; [All] selects each.
// Unsplit levels are descended, so "PID-8.1" on a PID-8 with no component
// separator is the whole field. MSH-1 and MSH-2 (and the FHS and BHS
// equivalents) are never decomposed: they match whole, and any component or
// repetition beneath them matches nothing.
//
// A path [ParsePath] cannot produce — a component with no field, a
// subcomponent with no component, [All] outside the occurrence and
// repetition slots, or any other negative index — resolves to nothing. An
// empty Segment is the one exception: it addresses segments whose
// identifier is empty, which only malformed input produces, so that every
// segment a message holds can be named.
func (m *Message) Resolve(p Path) []Match {
	if !p.wellFormed() {
		return nil
	}
	var matches []Match
	id := []byte(p.Segment)
	for i := range m.Segments {
		segment := &m.Segments[i]
		if !bytes.Equal(m.Raw(segment.ID), id) || !selects(p.SegmentOccurrence, segment.Occurrence) {
			continue
		}
		match := Match{Segment: i + 1, SegmentOccurrence: segment.Occurrence, message: m}
		if p.Field == 0 {
			match.Span = segment.Span
			matches = append(matches, match)
			continue
		}
		field := segment.Field(p.Field)
		if field == nil {
			continue
		}
		match.Field = field.Number
		if len(field.Repetitions) == 0 {
			// A header delimiter field: whole or nothing.
			if p.Repetition == 0 && p.Component == 0 {
				match.Span = field.Span
				matches = append(matches, match)
			}
			continue
		}
		if p.Repetition == 0 && p.Component == 0 {
			match.Span = field.Span
			matches = append(matches, match)
			continue
		}
		for r := range field.Repetitions {
			if !selects(p.Repetition, r+1) {
				continue
			}
			repetition := &field.Repetitions[r]
			match.Repetition = r + 1
			if p.Component == 0 {
				match.Span = repetition.Span
				matches = append(matches, match)
				continue
			}
			if p.Component > len(repetition.Components) {
				continue
			}
			component := &repetition.Components[p.Component-1]
			match.Component = p.Component
			if p.Subcomponent == 0 {
				match.Span = component.Span
				matches = append(matches, match)
				continue
			}
			if p.Subcomponent > len(component.Subcomponents) {
				continue
			}
			match.Subcomponent = p.Subcomponent
			match.Span = component.Subcomponents[p.Subcomponent-1].Span
			matches = append(matches, match)
		}
	}
	return matches
}

// wellFormed reports whether the path is structurally sensible: no
// level set below an unset one, wildcards only where allowed, no other
// negatives.
func (p Path) wellFormed() bool {
	if p.SegmentOccurrence < 0 && p.SegmentOccurrence != All {
		return false
	}
	if p.Repetition < 0 && p.Repetition != All {
		return false
	}
	if p.Field < 0 || p.Component < 0 || p.Subcomponent < 0 {
		return false
	}
	if p.Field == 0 && (p.Repetition != 0 || p.Component != 0 || p.Subcomponent != 0) {
		return false
	}
	if p.Component == 0 && p.Subcomponent != 0 {
		return false
	}
	return true
}

// selects reports whether a path index (0 = first, All = every, n = nth)
// selects the 1-based position.
func selects(want, position int) bool {
	switch want {
	case All:
		return true
	case 0:
		return position == 1
	default:
		return want == position
	}
}

// PathOf renders a hit's position as a canonical path, using the same
// collapse rules as [Match.Path] so hit-testing and querying name every
// element identically:
//
//   - the segment occurrence is shown only when more than one segment
//     shares the identifier;
//   - the repetition is shown only when the field has more than one;
//   - the component is shown only when the repetition has more than one,
//     or when a subcomponent is shown beneath it (so a subcomponent under an
//     unsplit component renders as ".1.n");
//   - the subcomponent is shown only when the component has more than one.
//
// Resolving the result returns the element the hit covered. A hit that does
// not belong to this message renders as the zero path.
func (m *Message) PathOf(hit Hit) Path {
	return m.renderPosition(hit.Segment, hit.Field, hit.Repetition, hit.Component, hit.Subcomponent)
}

// renderPosition is the one renderer behind Match.Path and PathOf. Its
// arguments are a concrete position in Hit/Match convention.
func (m *Message) renderPosition(seg, field, rep, comp, sub int) Path {
	if seg < 1 || seg > len(m.Segments) {
		return Path{}
	}
	segment := &m.Segments[seg-1]
	id := m.Raw(segment.ID)
	p := Path{Segment: string(id)}
	if m.countSegments(id) > 1 {
		p.SegmentOccurrence = segment.Occurrence
	}
	if field == 0 {
		return p
	}
	p.Field = field
	f := segment.Field(field)
	if f == nil || rep < 1 || rep > len(f.Repetitions) {
		return p
	}
	if len(f.Repetitions) > 1 {
		p.Repetition = rep
	}
	r := &f.Repetitions[rep-1]
	if comp < 1 || comp > len(r.Components) {
		return p
	}
	c := &r.Components[comp-1]
	showSub := sub >= 1 && sub <= len(c.Subcomponents) && len(c.Subcomponents) > 1
	if len(r.Components) > 1 || showSub {
		p.Component = comp
	}
	if showSub {
		p.Subcomponent = sub
	}
	return p
}

// countSegments is the number of segments carrying the identifier.
func (m *Message) countSegments(id []byte) int {
	n := 0
	for i := range m.Segments {
		if bytes.Equal(m.Raw(m.Segments[i].ID), id) {
			n++
		}
	}
	return n
}
