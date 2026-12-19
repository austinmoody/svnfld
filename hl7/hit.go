package hl7

// Hit is the result of resolving a byte offset: the innermost element that
// covers the offset, plus where that element sits in the tree.
//
// Every index is 1-based and counts every child at its level, including
// levels that hold exactly one child because their delimiter never appeared.
// An index is zero when resolution stopped above that level — an offset
// landing on a field separator, for instance, belongs to the segment but to
// no field.
type Hit struct {
	// Span covers the innermost element containing the offset.
	Span Span
	// Segment is the 1-based position of the segment in [Message.Segments],
	// so the segment itself is Segments[Segment-1].
	Segment int
	// SegmentID is the segment's identifier text.
	SegmentID string
	// SegmentOccurrence is the segment's 1-based occurrence among segments
	// sharing its identifier.
	SegmentOccurrence int
	// Field is the HL7 field number, or zero when the offset resolved no
	// further than the segment.
	Field int
	// Repetition is the 1-based repetition within the field, or zero.
	Repetition int
	// Component is the 1-based component within the repetition, or zero.
	Component int
	// Subcomponent is the 1-based subcomponent within the component, or zero.
	Subcomponent int
}

// HitAt resolves a byte offset in the source to the innermost element covering
// it, reporting false when no element does — an offset on a segment
// terminator, on a blank line, or outside the source entirely.
//
// Offsets that land on a delimiter resolve to the level that delimiter
// separates: the delimiter byte itself belongs to no child. Empty elements are
// hittable at their start (see [Span.HitContains]), so an empty field between
// two separators can still be reached.
func (m *Message) HitAt(offset int) (Hit, bool) {
	for i := range m.Segments {
		segment := &m.Segments[i]
		if !segment.Span.HitContains(offset) {
			continue
		}
		hit := Hit{
			Span:              segment.Span,
			Segment:           i + 1,
			SegmentID:         m.SegmentID(*segment),
			SegmentOccurrence: segment.Occurrence,
		}
		for f := range segment.Fields {
			field := &segment.Fields[f]
			if !field.Span.HitContains(offset) {
				continue
			}
			hit.Span, hit.Field = field.Span, field.Number
			for r := range field.Repetitions {
				repetition := &field.Repetitions[r]
				if !repetition.Span.HitContains(offset) {
					continue
				}
				hit.Span, hit.Repetition = repetition.Span, r+1
				for c := range repetition.Components {
					component := &repetition.Components[c]
					if !component.Span.HitContains(offset) {
						continue
					}
					hit.Span, hit.Component = component.Span, c+1
					for s := range component.Subcomponents {
						sub := component.Subcomponents[s]
						if !sub.Span.HitContains(offset) {
							continue
						}
						hit.Span, hit.Subcomponent = sub.Span, s+1
						break
					}
					break
				}
				break
			}
			break
		}
		return hit, true
	}
	return Hit{}, false
}
