package hl7

import (
	"bytes"
	"testing"
)

// invariantInputs is every input the corpus invariants run over: the fixture
// files, the pathological table, the binary case, and the MLLP-framed case.
func invariantInputs(t testing.TB) map[string][]byte {
	t.Helper()
	inputs := map[string][]byte{}
	for _, file := range loadCorpus(t) {
		inputs[file.Name] = file.Bytes
	}
	for _, tc := range pathologicalInputs {
		inputs["pathological/"+tc.Name] = []byte(tc.Input)
	}
	inputs["binary garbage"] = binaryGarbage
	inputs["mllp framed"] = mllpFramed
	return inputs
}

// TestRoundTripIsByteIdentical is the losslessness invariant: parsing and
// serializing returns the input exactly, whatever the input was.
func TestRoundTripIsByteIdentical(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			got := Parse(input).Serialize()
			if !bytes.Equal(got, input) {
				t.Errorf("round-trip changed the bytes:\n got %q\nwant %q", got, input)
			}
		})
	}
}

// TestTotalDecomposition is the decomposition invariant: every node of every
// message yields raw bytes and a decoded value without panicking, and every
// level below a present field holds at least one child.
func TestTotalDecomposition(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			m := Parse(input)
			for _, segment := range m.Segments {
				if !bytes.Equal(m.Raw(segment.Span), input[segment.Span.Start:segment.Span.End]) {
					t.Fatalf("segment raw bytes do not match the source at %+v", segment.Span)
				}
				_ = m.Value(segment.Span)
				for _, field := range segment.Fields {
					_ = m.Raw(field.Span)
					_ = m.Value(field.Span)
					// MSH-1 and MSH-2 are the only fields that are not
					// decomposed, because their values are the delimiters.
					undecomposed := isHeaderID(m.Raw(segment.ID)) && field.Number <= 2
					if len(field.Repetitions) == 0 && !undecomposed {
						t.Fatalf("%s-%d has no repetitions", m.SegmentID(segment), field.Number)
					}
					for _, repetition := range field.Repetitions {
						_ = m.Raw(repetition.Span)
						_ = m.Value(repetition.Span)
						if len(repetition.Components) == 0 {
							t.Fatalf("%s-%d has a repetition with no components", m.SegmentID(segment), field.Number)
						}
						for _, component := range repetition.Components {
							_ = m.Raw(component.Span)
							_ = m.Value(component.Span)
							if len(component.Subcomponents) == 0 {
								t.Fatalf("%s-%d has a component with no subcomponents", m.SegmentID(segment), field.Number)
							}
							for _, sub := range component.Subcomponents {
								_ = m.Raw(sub.Span)
								_ = m.Value(sub.Span)
							}
						}
					}
				}
			}
		})
	}
}

// TestExhaustiveOffsetSweep is the hit-testing invariant: every byte offset in
// every input resolves to an element that actually covers it, or to nothing,
// and never to a panic.
func TestExhaustiveOffsetSweep(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			m := Parse(input)
			for offset := 0; offset <= len(input); offset++ {
				hit, ok := m.HitAt(offset)
				if !ok {
					continue
				}
				if !hit.Span.HitContains(offset) {
					t.Fatalf("offset %d resolved to span %+v, which does not contain it", offset, hit.Span)
				}
				segment := m.Segments[hit.Segment-1]
				if !segment.Span.HitContains(offset) {
					t.Fatalf("offset %d resolved to segment %d, whose span %+v does not contain it",
						offset, hit.Segment, segment.Span)
				}
				if hit.SegmentID != m.SegmentID(segment) {
					t.Fatalf("offset %d reported segment %q, want %q", offset, hit.SegmentID, m.SegmentID(segment))
				}
				if hit.Span.Start < segment.Span.Start || hit.Span.End > segment.Span.End {
					t.Fatalf("offset %d resolved outside its segment: %+v not within %+v",
						offset, hit.Span, segment.Span)
				}
			}
		})
	}
}

// FuzzParse holds the never-fail and losslessness guarantees against inputs
// nobody thought to write down: the corpus seeds it, and the mutations go
// wherever they go.
func FuzzParse(f *testing.F) {
	for _, file := range loadCorpus(f) {
		f.Add(file.Bytes)
	}
	for _, tc := range pathologicalInputs {
		f.Add([]byte(tc.Input))
	}
	f.Add(binaryGarbage)

	f.Fuzz(func(t *testing.T, input []byte) {
		m := Parse(input)
		if !bytes.Equal(m.Serialize(), input) {
			t.Fatalf("round-trip changed the bytes:\n got %q\nwant %q", m.Serialize(), input)
		}
		for _, segment := range m.Segments {
			for _, field := range segment.Fields {
				_ = m.Value(field.Span)
				for _, repetition := range field.Repetitions {
					for _, component := range repetition.Components {
						for _, sub := range component.Subcomponents {
							_ = m.Value(sub.Span)
						}
					}
				}
			}
		}
		for offset := 0; offset <= len(input); offset++ {
			if hit, ok := m.HitAt(offset); ok && !hit.Span.HitContains(offset) {
				t.Fatalf("offset %d resolved to span %+v, which does not contain it", offset, hit.Span)
			}
		}
	})
}

// TestPathHitRoundTrip ties the parser, hit-test, renderer, and resolver
// together: every element the hit-test can reach renders to a path that
// resolves back to that element. It resolves the Path value rather than its
// string, because garbage input can produce segment identifiers the path
// grammar cannot spell.
func TestPathHitRoundTrip(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			m := Parse(input)
			for offset := 0; offset <= len(input); offset++ {
				hit, ok := m.HitAt(offset)
				if !ok {
					continue
				}
				path := m.PathOf(hit)
				matches := m.Resolve(path)
				same := 0
				for _, match := range matches {
					if match.Span == hit.Span {
						same++
					}
				}
				if same == 0 {
					t.Fatalf("offset %d: hit %+v rendered as %q (%+v) resolved to %+v, none with span %+v",
						offset, hit, path, path, matches, hit.Span)
				}
				if hit.Field != 0 && same != 1 {
					t.Fatalf("offset %d: path %q resolved to %d matches with span %+v, want exactly 1",
						offset, path, same, hit.Span)
				}
			}
		})
	}
}

// pathForms is every grammar shape, with a placeholder segment identifier
// that TestResolveNeverPanics substitutes from each message.
var pathForms = []Path{
	{},
	{SegmentOccurrence: 2},
	{SegmentOccurrence: All},
	{Field: 1},
	{Field: 3, Repetition: 2},
	{Field: 3, Repetition: All},
	{Field: 5, Component: 1},
	{Field: 3, Component: 4, Subcomponent: 2},
	{Field: 3, Repetition: 2, Component: 4},
	{Field: 3, Repetition: All, Component: 1},
	{SegmentOccurrence: 2, Field: 3, Component: 1},
	{SegmentOccurrence: All, Field: 3, Component: 1},
	{SegmentOccurrence: All, Field: 5, Repetition: All, Component: 1, Subcomponent: 1},
	{Field: 2},
	{Field: 2, Component: 1},
	{Field: 1, Repetition: 1, Component: 1, Subcomponent: 1},
	{Field: 999},
	{Field: 1, Component: 999},
	{Field: 1, Component: 1, Subcomponent: 999},
}

// TestResolveNeverPanics resolves every grammar form against every input,
// with segment identifiers drawn from the message itself plus a few it does
// not have, and requires every span to lie within the source.
func TestResolveNeverPanics(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			m := Parse(input)
			ids := map[string]bool{"PID": true, "MSH": true, "ZZZ": true, "": true}
			for _, segment := range m.Segments {
				ids[m.SegmentID(segment)] = true
			}
			for id := range ids {
				for _, form := range pathForms {
					p := form
					p.Segment = id
					for _, match := range m.Resolve(p) {
						if match.Span.Start < 0 || match.Span.End > len(m.Source) || match.Span.End < match.Span.Start {
							t.Fatalf("%s: span %+v outside source of %d bytes", p, match.Span, len(m.Source))
						}
						if match.Segment < 1 || match.Segment > len(m.Segments) {
							t.Fatalf("%s: segment index %d out of range", p, match.Segment)
						}
						_ = match.Path().String()
					}
				}
			}
		})
	}
}

// FuzzResolve holds the never-panic guarantee for the resolver and renderer
// against fuzzed messages.
func FuzzResolve(f *testing.F) {
	for _, file := range loadCorpus(f) {
		f.Add(file.Bytes)
	}
	for _, tc := range pathologicalInputs {
		f.Add([]byte(tc.Input))
	}
	f.Add(binaryGarbage)

	f.Fuzz(func(t *testing.T, input []byte) {
		m := Parse(input)
		ids := []string{"MSH", "PID", "OBX", ""}
		for _, segment := range m.Segments {
			ids = append(ids, m.SegmentID(segment))
		}
		for _, id := range ids {
			for _, form := range pathForms {
				p := form
				p.Segment = id
				for _, match := range m.Resolve(p) {
					if match.Span.Start < 0 || match.Span.End > len(input) || match.Span.End < match.Span.Start {
						t.Fatalf("%s: span %+v outside source", p, match.Span)
					}
					_ = match.Path().String()
				}
			}
		}
		for offset := 0; offset <= len(input); offset++ {
			if hit, ok := m.HitAt(offset); ok {
				found := false
				for _, match := range m.Resolve(m.PathOf(hit)) {
					if match.Span == hit.Span {
						found = true
					}
				}
				if !found {
					t.Fatalf("offset %d: hit %+v did not round-trip through %q", offset, hit, m.PathOf(hit))
				}
			}
		}
	})
}

// TestLeavesRoundTrip is the enumeration invariant: every leaf of every
// message, rendered as a path and resolved, comes back as exactly itself.
func TestLeavesRoundTrip(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			m := Parse(input)
			for _, leaf := range m.Leaves() {
				matches := m.Resolve(leaf.Path())
				if len(matches) != 1 || matches[0] != leaf {
					t.Fatalf("leaf %+v rendered as %q resolved to %+v", leaf, leaf.Path(), matches)
				}
			}
		})
	}
}

// TestCommitRoundTrips is the editing face of the losslessness invariant:
// committing nothing yields the same bytes, and the committed message
// re-applies to itself.
func TestCommitRoundTrips(t *testing.T) {
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			got, err := Parse(input).Commit()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Source, input) {
				t.Errorf("zero-edit Commit changed the bytes:\n got %q\nwant %q", got.Source, input)
			}
			again, err := got.Apply()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(again, got.Source) {
				t.Error("committed message does not re-apply to its own source")
			}
		})
	}
}

// TestApplyPreservesUntouchedBytes replaces every leaf of every input with a
// marker, one at a time, and checks that only that leaf's bytes moved.
func TestApplyPreservesUntouchedBytes(t *testing.T) {
	marker := []byte("<EDITED>")
	for name, input := range invariantInputs(t) {
		t.Run(name, func(t *testing.T) {
			m := Parse(input)
			for _, leaf := range m.Leaves() {
				got, err := m.Apply(Edit{leaf.Span, marker})
				if err != nil {
					t.Fatalf("%s: %v", leaf.Path(), err)
				}
				checkSplice(t, input, leaf.Span, marker, got)
			}
		})
	}
}
