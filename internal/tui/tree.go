package tui

import (
	"strconv"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// position identifies one element of a message in the convention of
// [hl7.Hit] and [hl7.Match]: every index is 1-based and counts every child at
// its level, and an index is zero when the position stops above that level.
// It is the tree's node identity — stable across dictionary changes and
// rebuilds, and usable as a map key.
type position struct {
	Segment, Field, Repetition, Component, Subcomponent int
}

// hit converts the position to the hit form the path renderer accepts.
func (p position) hit() hl7.Hit {
	return hl7.Hit{Segment: p.Segment, Field: p.Field, Repetition: p.Repetition, Component: p.Component, Subcomponent: p.Subcomponent}
}

// node is one row's worth of tree: where it is, what bytes it covers, and
// its place among the other nodes. Everything a row displays — path, name,
// type, value — is derived from these at render time, so nothing here goes
// stale when the dictionary version changes.
type node struct {
	pos position
	// span covers the element's bytes; zero for a virtual node.
	span hl7.Span
	// virtual marks a node synthesised from the dictionary for the
	// empty-field toggle: an element the message does not contain at all.
	virtual bool
	// parent is the index of the parent node, or -1 for a segment.
	parent int
	// children are the indices of the node's children in message order.
	children []int
	depth    int
}

// isEmpty reports whether the node has no bytes to show: a virtual node, or
// a present element between two delimiters. The "" null value has two bytes
// and is therefore not empty.
func (n *node) isEmpty() bool { return n.virtual || n.span.IsEmpty() }

// tree is the built node slice for one message under one dictionary.
type tree struct {
	nodes []node
	msg   *hl7.Message
}

// buildTree walks the parsed message and creates one node per segment, per
// field, per repetition when a field has more than one, per component when
// a repetition has more than one, and per subcomponent when a component has
// more than one — exactly the unsplit-level rule of the path renderer, so
// every node's path collapses the same way the CLI's do. MSH-1 and MSH-2
// have no repetitions and are leaves.
//
// With showEmpty set, the walk also synthesises virtual field nodes for
// every field number the segment lacks, up to the larger of the last present
// field and the dictionary's field count, and virtual component nodes under
// a populated, unsplit field whose data type the dictionary says is
// composite. Virtual nodes have no span.
func buildTree(msg *hl7.Message, layer spec.Layer, showEmpty bool) *tree {
	t := &tree{msg: msg}
	for i := range msg.Segments {
		seg := &msg.Segments[i]
		segIdx := t.add(node{pos: position{Segment: i + 1}, span: seg.Span, parent: -1})
		t.addFields(segIdx, seg, layer, showEmpty)
	}
	return t
}

// add appends a node, computes its depth from its parent, links it as a
// child, and returns its index.
func (t *tree) add(n node) int {
	idx := len(t.nodes)
	if n.parent >= 0 {
		n.depth = t.nodes[n.parent].depth + 1
		t.nodes[n.parent].children = append(t.nodes[n.parent].children, idx)
	}
	t.nodes = append(t.nodes, n)
	return idx
}

func (t *tree) addFields(segIdx int, seg *hl7.Segment, layer spec.Layer, showEmpty bool) {
	segPos := t.nodes[segIdx].pos
	last := 0
	if len(seg.Fields) > 0 {
		last = seg.Fields[len(seg.Fields)-1].Number
	}
	limit := last
	if showEmpty {
		if def, ok := layer.Segment(t.msg.SegmentID(*seg)); ok && len(def.Fields) > limit {
			limit = len(def.Fields)
		}
	}
	// Walk field numbers in order so virtual fields land in their slots;
	// fields are already in ascending number order in the parse.
	fi := 0
	for number := 1; number <= limit; number++ {
		if fi < len(seg.Fields) && seg.Fields[fi].Number == number {
			field := &seg.Fields[fi]
			fi++
			pos := segPos
			pos.Field = number
			fieldIdx := t.add(node{pos: pos, span: field.Span, parent: segIdx})
			t.addRepetitions(fieldIdx, field, layer, showEmpty)
			continue
		}
		if fi < len(seg.Fields) && seg.Fields[fi].Number < number {
			// Defensive: a field number out of order. Emit it where it is.
			field := &seg.Fields[fi]
			fi++
			pos := segPos
			pos.Field = field.Number
			fieldIdx := t.add(node{pos: pos, span: field.Span, parent: segIdx})
			t.addRepetitions(fieldIdx, field, layer, showEmpty)
			number--
			continue
		}
		if showEmpty {
			pos := segPos
			pos.Field = number
			t.add(node{pos: pos, virtual: true, parent: segIdx})
		}
	}
	// Any trailing fields with numbers beyond limit (cannot happen, since
	// limit >= last, but keep the walk total).
	for ; fi < len(seg.Fields); fi++ {
		field := &seg.Fields[fi]
		pos := segPos
		pos.Field = field.Number
		fieldIdx := t.add(node{pos: pos, span: field.Span, parent: segIdx})
		t.addRepetitions(fieldIdx, field, layer, showEmpty)
	}
}

func (t *tree) addRepetitions(fieldIdx int, field *hl7.Field, layer spec.Layer, showEmpty bool) {
	switch len(field.Repetitions) {
	case 0:
		// MSH-1, MSH-2 and equivalents: the delimiters themselves, leaves.
		return
	case 1:
		t.addComponents(fieldIdx, &field.Repetitions[0], 1, layer, showEmpty)
	default:
		for r := range field.Repetitions {
			rep := &field.Repetitions[r]
			pos := t.nodes[fieldIdx].pos
			pos.Repetition = r + 1
			repIdx := t.add(node{pos: pos, span: rep.Span, parent: fieldIdx})
			t.addComponents(repIdx, rep, r+1, layer, showEmpty)
		}
	}
}

func (t *tree) addComponents(parentIdx int, rep *hl7.Repetition, repNo int, layer spec.Layer, showEmpty bool) {
	parentPos := t.nodes[parentIdx].pos
	if len(rep.Components) == 1 {
		comp := &rep.Components[0]
		if len(comp.Subcomponents) > 1 {
			t.addSubcomponents(parentIdx, comp, repNo, 1)
			return
		}
		if showEmpty && !rep.Span.IsEmpty() {
			t.addVirtualComponents(parentIdx, repNo, layer)
		}
		return
	}
	for c := range rep.Components {
		comp := &rep.Components[c]
		pos := parentPos
		pos.Repetition = repNo
		pos.Component = c + 1
		compIdx := t.add(node{pos: pos, span: comp.Span, parent: parentIdx})
		if len(comp.Subcomponents) > 1 {
			t.addSubcomponents(compIdx, comp, repNo, c+1)
		}
	}
	if showEmpty {
		t.addVirtualComponents(parentIdx, repNo, layer)
	}
}

func (t *tree) addSubcomponents(parentIdx int, comp *hl7.Component, repNo, compNo int) {
	parentPos := t.nodes[parentIdx].pos
	for s := range comp.Subcomponents {
		pos := parentPos
		pos.Repetition = repNo
		pos.Component = compNo
		pos.Subcomponent = s + 1
		t.add(node{pos: pos, span: comp.Subcomponents[s].Span, parent: parentIdx})
	}
}

// addVirtualComponents appends virtual nodes for the components the field's
// data type defines beyond those the message split out. Under an unsplit
// populated field that is components 2..n; under a split field it is
// whatever follows the last present component.
func (t *tree) addVirtualComponents(parentIdx, repNo int, layer spec.Layer) {
	parentPos := t.nodes[parentIdx].pos
	segID := t.msg.SegmentID(t.msg.Segments[parentPos.Segment-1])
	def, ok := layer.Field(segID, parentPos.Field)
	if !ok {
		return
	}
	dt, ok := layer.DataType(def.DataType)
	if !ok || len(dt.Components) == 0 {
		return
	}
	present := 0
	for _, ci := range t.nodes[parentIdx].children {
		if c := t.nodes[ci].pos.Component; c > present {
			present = c
		}
	}
	if present == 0 {
		present = 1 // an unsplit value is component 1
	}
	for c := present + 1; c <= len(dt.Components); c++ {
		pos := parentPos
		pos.Repetition = repNo
		pos.Component = c
		t.add(node{pos: pos, virtual: true, parent: parentIdx})
	}
}

// pathString renders a node's path with the CLI's collapse rules. A real
// node goes through the message's own renderer; a virtual node has no
// element to render, so it extends its parent's path by one level. The
// segment identifier is message content — malformed input can put any
// byte there — so the result is passed through [termtext.Value].
func (t *tree) pathString(i int) string {
	n := &t.nodes[i]
	if !n.virtual {
		return termtext.Value([]byte(t.msg.PathOf(n.pos.hit()).String()))
	}
	parent := t.pathString(n.parent)
	if n.pos.Component > 0 {
		return parent + "." + strconv.Itoa(n.pos.Component)
	}
	return parent + "-" + strconv.Itoa(n.pos.Field)
}

// value returns the node's escape-decoded text, empty for a virtual node.
func (t *tree) value(i int) string {
	n := &t.nodes[i]
	if n.virtual {
		return ""
	}
	return t.msg.Value(n.span)
}

// segmentID returns the identifier of the segment the node belongs to,
// verbatim, for dictionary lookup. Render it with [termtext.Value].
func (t *tree) segmentID(i int) string {
	return t.msg.SegmentID(t.msg.Segments[t.nodes[i].pos.Segment-1])
}

// row is one visible line of the tree pane.
type row struct {
	node  int
	depth int
}

// flatten computes the visible rows in display order. A node is shown when
// it is not empty (or showEmpty is set) and, under a filter, when it or one
// of its descendants matched. Children are shown when the node is expanded
// or, under a filter, when a descendant matched — a match is always shown
// in context.
func (t *tree) flatten(expanded map[position]bool, showEmpty bool, matched []bool) []row {
	var rows []row
	var descMatched []bool
	if matched != nil {
		descMatched = t.descendantMatched(matched)
	}
	var walk func(i int)
	walk = func(i int) {
		n := &t.nodes[i]
		if !showEmpty && n.isEmpty() {
			return
		}
		if matched != nil && !matched[i] && !descMatched[i] {
			return
		}
		rows = append(rows, row{node: i, depth: n.depth})
		open := expanded[n.pos] || (matched != nil && descMatched[i])
		if !open {
			return
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	for i := range t.nodes {
		if t.nodes[i].parent == -1 {
			walk(i)
		}
	}
	return rows
}

// descendantMatched marks every node with a matched strict descendant.
// Nodes are appended parent-first, so a reverse pass propagates upward.
func (t *tree) descendantMatched(matched []bool) []bool {
	out := make([]bool, len(t.nodes))
	for i := len(t.nodes) - 1; i >= 0; i-- {
		if (matched[i] || out[i]) && t.nodes[i].parent >= 0 {
			out[t.nodes[i].parent] = true
		}
	}
	return out
}

// initialExpansion is the opening state: every segment open, everything
// beneath a field closed.
func (t *tree) initialExpansion() map[position]bool {
	expanded := make(map[position]bool)
	for i := range t.nodes {
		if t.nodes[i].parent == -1 {
			expanded[t.nodes[i].pos] = true
		}
	}
	return expanded
}
