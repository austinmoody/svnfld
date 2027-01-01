package hl7

import (
	"sort"
)

// ChangeKind says what kind of difference a [Change] reports.
type ChangeKind string

const (
	// ChangeChanged is a leaf value that differs between the two messages.
	ChangeChanged ChangeKind = "changed"
	// ChangeAdded is a node present only in the new message.
	ChangeAdded ChangeKind = "added"
	// ChangeRemoved is a node present only in the old message.
	ChangeRemoved ChangeKind = "removed"
	// ChangeMoved is a paired segment whose relative order differs between
	// the two messages.
	ChangeMoved ChangeKind = "moved"
)

// Change is one difference between two messages, addressed by the canonical
// path of the node that differs. Old and New carry the node's value —
// escape-decoded text, or the segment's raw source bytes at segment level —
// with the absent side empty for added and removed nodes. For a moved
// segment both sides hold its source bytes.
type Change struct {
	Path Path
	Kind ChangeKind
	Old  string
	New  string
}

// Diff compares two messages and returns every difference as a path-addressed
// [Change], in the order of b: paired nodes are reported where they sit in b,
// and nodes present only in a follow the paired nodes of the same parent in
// the order of a.
//
// Segments pair by identifier and occurrence, and fields, repetitions,
// components, and subcomponents pair by position within their parent; a node
// present on only one side produces exactly one change at its own level. Leaf
// values compare escape-decoded, each side with its own declared delimiters,
// so the same value written with different escape encodings produces no
// change; an empty node and an absent node do differ. Paired segments whose
// relative order changed are additionally reported as [ChangeMoved] via a
// longest-common-ordering pass.
//
// Diff never mutates either message and never fails: like [Parse], it accepts
// any input, and depends on nothing outside the standard library.
func Diff(a, b *Message) []Change {
	d := newDiffer(a, b)
	d.segments()
	return d.out
}

// DiffAt resolves p in both messages, pairs the resolved elements by their
// concrete position — segment occurrence and repetition, the levels a wildcard
// in the path can expand — and compares each pair as a subtree with the same
// rules as [Diff]. Pairing by position rather than by list index keeps an
// element that resolves in only one input from shifting the pairing of every
// element after it, and merging the two sides in ascending position order keeps
// the change order identical to what [Diff] reports for the same nodes. An
// element that resolves in only one input is reported as added or removed at
// its own path, also when its parent is absent from the other input. A path
// that resolves nowhere yields an empty slice.
//
// Moved segments are never reported here: a move is relative to segments
// outside the path, and only whole-message [Diff] detects them.
func DiffAt(a, b *Message, p Path) []Change {
	d := newDiffer(a, b)
	ma := a.Resolve(p)
	mb := b.Resolve(p)
	aByKey := make(map[atKey]Match, len(ma))
	bByKey := make(map[atKey]Match, len(mb))
	keys := make(map[atKey]struct{}, len(ma)+len(mb))
	for _, m := range ma {
		k := atKey{m.SegmentOccurrence, m.Repetition}
		aByKey[k] = m
		keys[k] = struct{}{}
	}
	for _, m := range mb {
		k := atKey{m.SegmentOccurrence, m.Repetition}
		bByKey[k] = m
		keys[k] = struct{}{}
	}
	sorted := make([]atKey, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].occ != sorted[j].occ {
			return sorted[i].occ < sorted[j].occ
		}
		return sorted[i].rep < sorted[j].rep
	})
	for _, k := range sorted {
		am, aok := aByKey[k]
		bm, bok := bByKey[k]
		switch {
		case aok && bok:
			d.subtree(refOf(am), refOf(bm))
		case aok:
			d.unpaired(refOf(am), false)
		default:
			d.unpaired(refOf(bm), true)
		}
	}
	return d.out
}

// atKey is the concrete position a resolved match pairs on: the segment
// occurrence and the field repetition. The path fixes every other level.
type atKey struct {
	occ int
	rep int
}

// differ carries the two messages through one comparison, with memoized
// lookups so that rendering a node's path and span stays amortized O(1) per
// node even in a message with many segments or fields.
type differ struct {
	a, b *Message
	out  []Change

	segCounts map[*Message]map[string]int
	segIndex  map[*Message]map[segKey]int
	fields    map[*Message]map[fieldKey]*Field
}

// newDiffer returns a differ with its lookup caches initialized.
func newDiffer(a, b *Message) *differ {
	return &differ{
		a:         a,
		b:         b,
		segCounts: map[*Message]map[string]int{},
		segIndex:  map[*Message]map[segKey]int{},
		fields:    map[*Message]map[fieldKey]*Field{},
	}
}

// ref identifies one node in one message: the segment by its 1-based index
// in the message's segment list, plus the field number and the 1-based
// repetition, component, and subcomponent positions. A zero below the
// segment means the node is that level's whole: field 0 is the segment,
// repetition 0 the field, and so on.
type ref struct {
	m                     *Message
	seg                   int
	field, rep, comp, sub int
}

// refOf converts a resolver match to a ref.
func refOf(m Match) ref {
	return ref{m: m.message, seg: m.Segment, field: m.Field, rep: m.Repetition, comp: m.Component, sub: m.Subcomponent}
}

// segKey pairs a segment identifier with its occurrence.
type segKey struct {
	id  string
	occ int
}

// fieldKey pairs a segment index with a field number.
type fieldKey struct {
	seg    int
	number int
}

// segPair is a pair of segment indexes, 0-based; a negative a means the
// segment exists only in b.
type segPair struct{ a, b int }

// segments pairs the two messages' segments and diffs them in b's order,
// reporting moved segments and unpaired segments on either side.
func (d *differ) segments() {
	pairs := make([]segPair, len(d.b.Segments))
	pairedA := make([]bool, len(d.a.Segments))
	var paired []segPair
	for bi := range d.b.Segments {
		k := segKey{string(d.b.Raw(d.b.Segments[bi].ID)), d.b.Segments[bi].Occurrence}
		if ai := d.segmentIndexOf(d.a, k); ai >= 0 {
			pairs[bi] = segPair{ai, bi}
			pairedA[ai] = true
			paired = append(paired, segPair{ai, bi})
		} else {
			pairs[bi] = segPair{-1, bi}
		}
	}
	moved := movedSet(paired)
	for bi, p := range pairs {
		if p.a < 0 {
			d.unpaired(ref{d.b, bi + 1, 0, 0, 0, 0}, true)
			continue
		}
		if moved[p] {
			d.out = append(d.out, Change{
				Path: d.pathOf(ref{d.a, p.a + 1, 0, 0, 0, 0}, ref{d.b, bi + 1, 0, 0, 0, 0}),
				Kind: ChangeMoved,
				Old:  string(d.a.Raw(d.a.Segments[p.a].Span)),
				New:  string(d.b.Raw(d.b.Segments[bi].Span)),
			})
		}
		d.segment(ref{d.a, p.a + 1, 0, 0, 0, 0}, ref{d.b, bi + 1, 0, 0, 0, 0})
	}
	for ai := range d.a.Segments {
		if !pairedA[ai] {
			d.unpaired(ref{d.a, ai + 1, 0, 0, 0, 0}, false)
		}
	}
}

// movedSet reports which paired segments sit outside a longest common
// ordering of the two messages' segment orders: the pairs whose relative
// order changed. paired is in b's order; the pass runs over the same pairs
// in a's order, finding a longest increasing subsequence of their b indexes.
func movedSet(paired []segPair) map[segPair]bool {
	byA := make([]segPair, len(paired))
	copy(byA, paired)
	sort.Slice(byA, func(i, j int) bool { return byA[i].a < byA[j].a })

	n := len(byA)
	tails := make([]int, 0, n)    // index in byA of the smallest tail of each LIS length
	tailsVal := make([]int, 0, n) // that tail's b index
	prev := make([]int, n)
	for i, p := range byA {
		lo, hi := 0, len(tailsVal)
		for lo < hi {
			mid := (lo + hi) / 2
			if tailsVal[mid] < p.b {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		if lo == len(tailsVal) {
			tailsVal = append(tailsVal, p.b)
			tails = append(tails, i)
		} else {
			tailsVal[lo] = p.b
			tails[lo] = i
		}
		if lo > 0 {
			prev[i] = tails[lo-1]
		} else {
			prev[i] = -1
		}
	}
	inLIS := make([]bool, n)
	if len(tails) > 0 {
		for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
			inLIS[i] = true
		}
	}
	moved := make(map[segPair]bool)
	for i, p := range byA {
		if !inLIS[i] {
			moved[p] = true
		}
	}
	return moved
}

// segment diffs one paired segment's fields, pairing them by number.
func (d *differ) segment(ra, rb ref) {
	sa := &d.a.Segments[ra.seg-1]
	sb := &d.b.Segments[rb.seg-1]
	aFields := fieldIndex(sa)
	pairedA := make([]bool, len(sa.Fields))
	for _, fb := range sb.Fields {
		rb2 := ref{d.b, rb.seg, fb.Number, 0, 0, 0}
		if ai, ok := aFields[fb.Number]; ok {
			pairedA[ai] = true
			d.field(ref{d.a, ra.seg, sa.Fields[ai].Number, 0, 0, 0}, rb2)
		} else {
			d.unpaired(rb2, true)
		}
	}
	for ai, fa := range sa.Fields {
		if !pairedA[ai] {
			d.unpaired(ref{d.a, ra.seg, fa.Number, 0, 0, 0}, false)
		}
	}
}

// fieldIndex maps a segment's fields by number to their index.
func fieldIndex(s *Segment) map[int]int {
	idx := make(map[int]int, len(s.Fields))
	for i := range s.Fields {
		idx[s.Fields[i].Number] = i
	}
	return idx
}

// field diffs one paired field's repetitions, pairing them by position. A
// field with no repetitions — MSH-1, MSH-2, and the FHS/BHS equivalents —
// is itself the leaf and compares whole.
func (d *differ) field(ra, rb ref) {
	fa := d.fieldNode(ra)
	fb := d.fieldNode(rb)
	if fa == nil || fb == nil {
		return
	}
	if len(fa.Repetitions) == 0 || len(fb.Repetitions) == 0 {
		d.leaf(ra, rb)
		return
	}
	for r := 0; r < len(fb.Repetitions); r++ {
		if r < len(fa.Repetitions) {
			d.repetition(ref{d.a, ra.seg, ra.field, r + 1, 0, 0}, ref{d.b, rb.seg, rb.field, r + 1, 0, 0})
		} else {
			d.unpaired(ref{d.b, rb.seg, rb.field, r + 1, 0, 0}, true)
		}
	}
	for r := len(fb.Repetitions); r < len(fa.Repetitions); r++ {
		d.unpaired(ref{d.a, ra.seg, ra.field, r + 1, 0, 0}, false)
	}
}

// repetition diffs one paired repetition's components by position.
func (d *differ) repetition(ra, rb ref) {
	pa := d.repNode(ra)
	pb := d.repNode(rb)
	if pa == nil || pb == nil {
		return
	}
	ca, cb := pa.Components, pb.Components
	for c := 0; c < len(cb); c++ {
		if c < len(ca) {
			d.component(ref{d.a, ra.seg, ra.field, ra.rep, c + 1, 0}, ref{d.b, rb.seg, rb.field, rb.rep, c + 1, 0})
		} else {
			d.unpaired(ref{d.b, rb.seg, rb.field, rb.rep, c + 1, 0}, true)
		}
	}
	for c := len(cb); c < len(ca); c++ {
		d.unpaired(ref{d.a, ra.seg, ra.field, ra.rep, c + 1, 0}, false)
	}
}

// component diffs one paired component's subcomponents by position.
func (d *differ) component(ra, rb ref) {
	pa := d.compNode(ra)
	pb := d.compNode(rb)
	if pa == nil || pb == nil {
		return
	}
	sa, sb := pa.Subcomponents, pb.Subcomponents
	for s := 0; s < len(sb); s++ {
		if s < len(sa) {
			d.leaf(ref{d.a, ra.seg, ra.field, ra.rep, ra.comp, s + 1}, ref{d.b, rb.seg, rb.field, rb.rep, rb.comp, s + 1})
		} else {
			d.unpaired(ref{d.b, rb.seg, rb.field, rb.rep, rb.comp, s + 1}, true)
		}
	}
	for s := len(sb); s < len(sa); s++ {
		d.unpaired(ref{d.a, ra.seg, ra.field, ra.rep, ra.comp, s + 1}, false)
	}
}

// subtree compares the subtrees two resolved matches root, at whatever level
// the path stopped.
func (d *differ) subtree(ra, rb ref) {
	switch {
	case ra.field == 0:
		d.segment(ra, rb)
	case ra.rep == 0:
		d.field(ra, rb)
	case ra.comp == 0:
		d.repetition(ra, rb)
	case ra.sub == 0:
		d.component(ra, rb)
	default:
		d.leaf(ra, rb)
	}
}

// leaf compares two paired nodes' escape-decoded values.
func (d *differ) leaf(ra, rb ref) {
	va := d.value(ra)
	vb := d.value(rb)
	if va != vb {
		d.out = append(d.out, Change{Path: d.pathOf(ra, rb), Kind: ChangeChanged, Old: va, New: vb})
	}
}

// unpaired reports a node present on only one side as a single change at its
// own level, with nothing beneath it: raw source bytes for a segment,
// escape-decoded value otherwise.
func (d *differ) unpaired(r ref, added bool) {
	c := Change{Path: d.pathOf(r, ref{}), Kind: ChangeRemoved}
	if added {
		c.Kind = ChangeAdded
	}
	if r.field == 0 {
		raw := string(r.m.Raw(r.m.Segments[r.seg-1].Span))
		if added {
			c.New = raw
		} else {
			c.Old = raw
		}
	} else {
		v := r.m.Value(d.spanOf(r))
		if added {
			c.New = v
		} else {
			c.Old = v
		}
	}
	d.out = append(d.out, c)
}

// value returns the node's escape-decoded text.
func (d *differ) value(r ref) string {
	return r.m.Value(d.spanOf(r))
}

// spanOf returns the span of the node a ref addresses, clamped to an empty
// span when the ref runs past the tree.
func (d *differ) spanOf(r ref) Span {
	m := r.m
	if r.seg < 1 || r.seg > len(m.Segments) {
		return Span{}
	}
	seg := &m.Segments[r.seg-1]
	if r.field == 0 {
		return seg.Span
	}
	f := d.fieldNode(r)
	if f == nil {
		return Span{}
	}
	if r.rep == 0 {
		return f.Span
	}
	if r.rep > len(f.Repetitions) {
		return Span{}
	}
	rep := &f.Repetitions[r.rep-1]
	if r.comp == 0 {
		return rep.Span
	}
	if r.comp > len(rep.Components) {
		return Span{}
	}
	comp := &rep.Components[r.comp-1]
	if r.sub == 0 {
		return comp.Span
	}
	if r.sub > len(comp.Subcomponents) {
		return Span{}
	}
	return comp.Subcomponents[r.sub-1].Span
}

// fieldNode returns the field a ref addresses, or nil when the ref runs past
// the tree. The parser places field number n at Fields[n-1], so that slot is
// checked first; a hand-built Segment falls back to a scan, memoized.
func (d *differ) fieldNode(r ref) *Field {
	if r.m == nil || r.seg < 1 || r.seg > len(r.m.Segments) {
		return nil
	}
	seg := &r.m.Segments[r.seg-1]
	if r.field >= 1 && r.field <= len(seg.Fields) && seg.Fields[r.field-1].Number == r.field {
		return &seg.Fields[r.field-1]
	}
	bySeg := d.fields[r.m]
	if bySeg == nil {
		bySeg = map[fieldKey]*Field{}
		d.fields[r.m] = bySeg
	}
	k := fieldKey{r.seg, r.field}
	if f, ok := bySeg[k]; ok {
		return f
	}
	f := seg.Field(r.field)
	bySeg[k] = f
	return f
}

// repNode returns the repetition a ref addresses, or nil.
func (d *differ) repNode(r ref) *Repetition {
	f := d.fieldNode(r)
	if f == nil || r.rep < 1 || r.rep > len(f.Repetitions) {
		return nil
	}
	return &f.Repetitions[r.rep-1]
}

// compNode returns the component a ref addresses, or nil.
func (d *differ) compNode(r ref) *Component {
	rep := d.repNode(r)
	if rep == nil || r.comp < 1 || r.comp > len(rep.Components) {
		return nil
	}
	return &rep.Components[r.comp-1]
}

// pathOf renders a node's canonical path, showing an index at a level when
// either message would show it there — the collapse rules of both sides
// unioned — so the path resolves to the node in each message that holds it.
// The zero ref stands for a side that does not hold the node.
func (d *differ) pathOf(ra, rb ref) Path {
	r := rb
	if r.m == nil {
		r = ra
	}
	if r.m == nil {
		return Path{}
	}
	m := r.m
	other := d.b
	if m == d.b {
		other = d.a
	}
	seg := &m.Segments[r.seg-1]
	id := string(m.Raw(seg.ID))
	p := Path{Segment: id}
	if d.countSegments(m, id) > 1 || d.countSegments(other, id) > 1 {
		p.SegmentOccurrence = seg.Occurrence
	}
	if r.field == 0 {
		return p
	}
	p.Field = r.field
	osIdx := d.segmentIndexOf(other, segKey{id, seg.Occurrence})
	if osIdx >= 0 {
		osIdx++
	}
	reps := d.repCount(m, r.seg, r.field)
	otherReps := d.repCount(other, osIdx, r.field)
	if r.rep != 0 && (reps > 1 || otherReps > 1) {
		p.Repetition = r.rep
	}
	if r.comp == 0 && r.sub == 0 {
		return p
	}
	comps, subs := d.compCounts(m, r.seg, r.field, r.rep, r.comp)
	otherComps, otherSubs := d.compCounts(other, osIdx, r.field, r.rep, r.comp)
	showSub := r.sub != 0 && (subs > 1 || otherSubs > 1)
	if r.comp != 0 && (comps > 1 || otherComps > 1 || showSub) {
		p.Component = r.comp
	}
	if showSub {
		p.Subcomponent = r.sub
	}
	return p
}

// countSegments is [Message.countSegments], memoized per message via a
// one-pass index built on first use.
func (d *differ) countSegments(m *Message, id string) int {
	d.ensureSegIndex(m)
	return d.segCounts[m][id]
}

// segmentIndexOf returns the 0-based index of the segment with key k in m, or
// -1, memoized per message via a one-pass index built on first use.
func (d *differ) segmentIndexOf(m *Message, k segKey) int {
	d.ensureSegIndex(m)
	idx, ok := d.segIndex[m][k]
	if !ok {
		return -1
	}
	return idx
}

// ensureSegIndex builds the per-message segment index and identifier counts in
// one pass, so later lookups are O(1).
func (d *differ) ensureSegIndex(m *Message) {
	if _, ok := d.segIndex[m]; ok {
		return
	}
	byKey := make(map[segKey]int, len(m.Segments))
	counts := make(map[string]int, len(m.Segments))
	for i := range m.Segments {
		id := string(m.Raw(m.Segments[i].ID))
		byKey[segKey{id, m.Segments[i].Occurrence}] = i
		counts[id]++
	}
	d.segIndex[m] = byKey
	d.segCounts[m] = counts
}

// repCount is the number of repetitions the field at (segIdx, field) holds,
// 0 when the message, segment, or field is absent.
func (d *differ) repCount(m *Message, segIdx, field int) int {
	f := d.fieldNode(ref{m, segIdx, field, 0, 0, 0})
	if f == nil {
		return 0
	}
	return len(f.Repetitions)
}

// compCounts is the repetition's component count and, when comp is valid,
// that component's subcomponent count.
func (d *differ) compCounts(m *Message, segIdx, field, rep, comp int) (comps, subs int) {
	f := d.fieldNode(ref{m, segIdx, field, 0, 0, 0})
	if f == nil || rep < 1 || rep > len(f.Repetitions) {
		return 0, 0
	}
	r := &f.Repetitions[rep-1]
	comps = len(r.Components)
	if comp < 1 || comp > comps {
		return comps, 0
	}
	return comps, len(r.Components[comp-1].Subcomponents)
}
