package hl7

// Leaves returns one match per populated leaf of the message, in message
// order. A leaf is the deepest level a value was actually split into: a
// subcomponent; a component holding no subcomponent separator; a repetition
// holding no component separator; a field holding no repetition separator;
// or, for MSH-1 and MSH-2 (and the FHS and BHS equivalents), the whole
// field, which never decomposes.
//
// Each match carries the same positions [Message.Resolve] would return for
// that element, so resolving a leaf's [Match.Path] returns the leaf again and
// hit-testing, querying, and enumeration name every element identically.
// Empty leaves — a component between two separators, say — are included;
// callers that only want values filter on the span.
//
// Leaves reads nothing but spans, never panics, and returns an empty slice
// for a message with no segments.
func (m *Message) Leaves() []Match {
	leaves := []Match{}
	for i := range m.Segments {
		segment := &m.Segments[i]
		base := Match{Segment: i + 1, SegmentOccurrence: segment.Occurrence, message: m}
		for f := range segment.Fields {
			field := &segment.Fields[f]
			match := base
			match.Field = field.Number
			if len(field.Repetitions) <= 1 {
				leaves = m.appendFieldLeaves(leaves, match, field)
				continue
			}
			for r := range field.Repetitions {
				match.Repetition = r + 1
				leaves = m.appendRepetitionLeaves(leaves, match, &field.Repetitions[r])
			}
		}
	}
	return leaves
}

// appendFieldLeaves handles a field with zero or one repetition. With none
// the field is a delimiter field and is itself the leaf; with one, the leaf
// is the field when that repetition is unsplit, otherwise its components,
// addressed through repetition 1 as the resolver does.
func (m *Message) appendFieldLeaves(leaves []Match, match Match, field *Field) []Match {
	if len(field.Repetitions) == 0 || unsplit(&field.Repetitions[0]) {
		match.Span = field.Span
		return append(leaves, match)
	}
	match.Repetition = 1
	return m.appendRepetitionLeaves(leaves, match, &field.Repetitions[0])
}

// appendRepetitionLeaves emits the leaves beneath one repetition: the
// repetition itself when unsplit, otherwise each component or its
// subcomponents.
func (m *Message) appendRepetitionLeaves(leaves []Match, match Match, rep *Repetition) []Match {
	if unsplit(rep) {
		match.Span = rep.Span
		return append(leaves, match)
	}
	for c := range rep.Components {
		component := &rep.Components[c]
		match.Component = c + 1
		if len(component.Subcomponents) <= 1 {
			match.Subcomponent = 0
			match.Span = component.Span
			leaves = append(leaves, match)
			continue
		}
		for s := range component.Subcomponents {
			match.Subcomponent = s + 1
			match.Span = component.Subcomponents[s].Span
			leaves = append(leaves, match)
		}
	}
	return leaves
}

// unsplit reports whether a repetition holds a single component with a
// single subcomponent — no separator below the repetition level.
func unsplit(rep *Repetition) bool {
	return len(rep.Components) <= 1 && (len(rep.Components) == 0 || len(rep.Components[0].Subcomponents) <= 1)
}
