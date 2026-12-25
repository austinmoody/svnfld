package tui

import (
	"fmt"
	"strings"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// detailLine is one label/value pair of the detail pane.
type detailLine struct {
	label string
	value string
}

// detailLines describes the selected node. It is pure text: the view wraps
// and styles it. A negative node index (nothing selected) yields no lines.
func detailLines(tr *tree, layer spec.Layer, i int) []detailLine {
	if tr == nil || i < 0 || i >= len(tr.nodes) {
		return nil
	}
	n := &tr.nodes[i]
	segID := tr.segmentID(i)
	in := annotate(layer, segID, n.pos)
	if n.pos.Field == 0 {
		return segmentLines(tr, layer, i, segID, in)
	}
	var lines []detailLine
	lines = append(lines, detailLine{"Segment", termtext.Value([]byte(segID)) + " — " + in.segmentLabel()})
	fieldPath := termtext.Value([]byte(tr.msg.PathOf(hl7.Hit{Segment: n.pos.Segment, Field: n.pos.Field}).String()))
	if in.fieldOK {
		lines = append(lines, detailLine{"Field", fmt.Sprintf("%s %s (%s)", fieldPath, in.field.Name, in.field.DataType)})
	} else {
		lines = append(lines, detailLine{"Field", fieldPath + " " + unknown})
	}
	if n.pos.Repetition > 0 && n.pos.Component == 0 {
		lines = append(lines, detailLine{"Repetition", fmt.Sprintf("%d", n.pos.Repetition)})
	}
	if n.pos.Component > 0 {
		comp := annotate(layer, segID, position{Segment: n.pos.Segment, Field: n.pos.Field, Repetition: n.pos.Repetition, Component: n.pos.Component})
		lines = append(lines, detailLine{"Component", fmt.Sprintf("%d %s (%s)", n.pos.Component, comp.elemName(), comp.elemType())})
	}
	if n.pos.Subcomponent > 0 {
		lines = append(lines, detailLine{"Subcomponent", fmt.Sprintf("%d %s (%s)", n.pos.Subcomponent, in.elemName(), in.elemType())})
	}
	lines = append(lines, detailLine{"Type", in.typeLabel()})
	if in.expansionOK && len(in.expansion.Components) > 0 {
		var sb strings.Builder
		for c, comp := range in.expansion.Components {
			if c > 0 {
				sb.WriteByte('\n')
			}
			fmt.Fprintf(&sb, "%d %s %s", c+1, comp.Name, comp.DataType)
		}
		lines = append(lines, detailLine{"Components", sb.String()})
	}
	lines = append(lines,
		detailLine{"Optionality", in.optionalityLabel()},
		detailLine{"Repeats", in.repeatLabel(n.pos)},
		detailLine{"Length", in.lengthLabel()},
		detailLine{"Table", in.tableLabel()},
	)
	if n.virtual {
		lines = append(lines, detailLine{"Value", "not present in this message"})
	} else {
		lines = append(lines,
			detailLine{"Decoded", termtext.Value([]byte(tr.msg.Value(n.span)))},
			detailLine{"Raw", termtext.Value(tr.msg.Raw(n.span))},
		)
		if v := tableValue(layer, in, tr.msg.Value(n.span)); v != "" {
			lines = append(lines, detailLine{"Meaning", v})
		}
	}
	lines = append(lines, diagnosticLines(tr.msg, n)...)
	return lines
}

// segmentLines is the detail pane for a segment node.
func segmentLines(tr *tree, layer spec.Layer, i int, segID string, in info) []detailLine {
	n := &tr.nodes[i]
	seg := tr.msg.Segments[n.pos.Segment-1]
	defined := unknown
	if def, ok := layer.Segment(segID); ok {
		defined = fmt.Sprintf("%d", len(def.Fields))
	}
	present := 0
	if len(seg.Fields) > 0 {
		present = seg.Fields[len(seg.Fields)-1].Number
	}
	lines := []detailLine{
		{"Segment", termtext.Value([]byte(segID)) + " — " + in.segmentLabel()},
		{"Occurrence", fmt.Sprintf("%d", seg.Occurrence)},
		{"Fields defined", defined},
		{"Fields present", fmt.Sprintf("%d", present)},
		{"Span", fmt.Sprintf("[%d, %d)", n.span.Start, n.span.End)},
		{"Raw", termtext.Value(tr.msg.Raw(n.span))},
	}
	return append(lines, diagnosticLines(tr.msg, n)...)
}

// tableValue looks the decoded value up in the element's table, when the
// element has one and the value is a single code.
func tableValue(layer spec.Layer, in info, value string) string {
	if !in.tableOK || value == "" {
		return ""
	}
	tbl, ok := layer.Table(in.table)
	if !ok {
		return ""
	}
	if entry, ok := tbl.Lookup(value); ok {
		return entry.Description
	}
	return ""
}

// diagnosticLines lists every parse diagnostic whose span intersects the
// node's span, or sits exactly on it when empty.
func diagnosticLines(msg *hl7.Message, n *node) []detailLine {
	if n.virtual {
		return nil
	}
	var lines []detailLine
	for _, d := range msg.Diagnostics {
		if d.Span == nil {
			continue
		}
		if intersects(*d.Span, n.span) {
			lines = append(lines, detailLine{"Diagnostic", string(d.Kind) + ": " + d.Message})
		}
	}
	return lines
}

// intersects reports whether two spans share a byte, treating an empty span
// as a point that intersects whatever contains its offset.
func intersects(a, b hl7.Span) bool {
	if a.IsEmpty() {
		return b.HitContains(a.Start)
	}
	if b.IsEmpty() {
		return a.HitContains(b.Start)
	}
	return a.Start < b.End && b.Start < a.End
}
