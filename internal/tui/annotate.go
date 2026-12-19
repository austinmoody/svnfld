package tui

import (
	"fmt"

	"github.com/austinmoody/svnfld/hl7/spec"
)

// unknown is what every dictionary-derived line reads when the effective
// dictionary has no entry. It is never blank, so a missing definition is
// visible rather than silent.
const unknown = "unknown"

// info is what the dictionary says about one position: the element's own
// name and type, the metadata of the field it belongs to, and the expansion
// of its data type. Missing entries leave the ok flags false and the
// strings empty; render with the accessor methods, which substitute
// [unknown].
type info struct {
	segmentName string
	segmentOK   bool
	// field is the definition of the position's field, whatever the level.
	field   spec.Field
	fieldOK bool
	// name and dataType describe the element at the position's own level:
	// the field for a field or repetition, the component for a component,
	// the subcomponent for a subcomponent.
	name     string
	dataType string
	elemOK   bool
	// length, optionality and table are the element's own, which for a
	// component come from the parent type's component list.
	length      int
	optionality spec.Optionality
	table       string
	// expansion is the element's data type definition when known.
	expansion   spec.DataType
	expansionOK bool
	// tableName is the table's name when the table is defined.
	tableName string
	tableOK   bool
}

// annotate looks a position up in a layer. It never fails: an unknown
// segment, field, or type simply leaves the corresponding ok flag false.
func annotate(layer spec.Layer, segmentID string, pos position) info {
	var in info
	if seg, ok := layer.Segment(segmentID); ok {
		in.segmentName, in.segmentOK = seg.Name, true
	}
	if pos.Field == 0 {
		return in
	}
	field, ok := layer.Field(segmentID, pos.Field)
	if !ok {
		return in
	}
	in.field, in.fieldOK = field, true
	in.name, in.dataType, in.elemOK = field.Name, field.DataType, true
	in.length, in.optionality, in.table = field.Length, field.Optionality, field.Table
	if pos.Component > 0 {
		comp, ok := componentOf(layer, field.DataType, pos.Component)
		if !ok {
			in.elemOK = false
			in.name, in.dataType, in.length, in.optionality, in.table = "", "", 0, "", ""
		} else {
			in.name, in.dataType = comp.Name, comp.DataType
			in.length, in.optionality, in.table = comp.Length, comp.Optionality, comp.Table
			if pos.Subcomponent > 0 {
				sub, ok := componentOf(layer, comp.DataType, pos.Subcomponent)
				if !ok {
					in.elemOK = false
					in.name, in.dataType, in.length, in.optionality, in.table = "", "", 0, "", ""
				} else {
					in.name, in.dataType = sub.Name, sub.DataType
					in.length, in.optionality, in.table = sub.Length, sub.Optionality, sub.Table
				}
			}
		}
	}
	if in.elemOK {
		if dt, ok := layer.DataType(in.dataType); ok {
			in.expansion, in.expansionOK = dt, true
		}
	}
	if in.table != "" {
		if tbl, ok := layer.Table(in.table); ok {
			in.tableName, in.tableOK = tbl.Name, true
		}
	}
	return in
}

// componentOf returns the n-th (1-based) component of a data type.
func componentOf(layer spec.Layer, typeName string, n int) (spec.Component, bool) {
	dt, ok := layer.DataType(typeName)
	if !ok || n < 1 || n > len(dt.Components) {
		return spec.Component{}, false
	}
	return dt.Components[n-1], true
}

// Accessors render each line's text, substituting [unknown].

func (in info) segmentLabel() string {
	if !in.segmentOK {
		return unknown
	}
	return in.segmentName
}

func (in info) elemName() string {
	if !in.elemOK {
		return unknown
	}
	return in.name
}

func (in info) elemType() string {
	if !in.elemOK {
		return unknown
	}
	return in.dataType
}

// typeLabel renders "XPN — Extended Person Name", or the name alone when the
// type has no definition.
func (in info) typeLabel() string {
	if !in.elemOK {
		return unknown
	}
	if !in.expansionOK {
		return in.dataType + " — " + unknown
	}
	return in.dataType + " — " + in.expansion.Name
}

func (in info) optionalityLabel() string {
	if !in.elemOK {
		return unknown
	}
	return string(in.optionality) + " — " + optionalityMeaning(in.optionality)
}

func optionalityMeaning(o spec.Optionality) string {
	switch o {
	case spec.Optional:
		return "Optional"
	case spec.Required:
		return "Required"
	case spec.Conditional:
		return "Conditional"
	case spec.BackwardCompatible:
		return "Backward compatible"
	case spec.NotUsed:
		return "Not used"
	case spec.Withdrawn:
		return "Withdrawn"
	}
	return unknown
}

// repeatLabel is the field's repeat rule. Components never repeat.
func (in info) repeatLabel(pos position) string {
	if !in.fieldOK {
		return unknown
	}
	if pos.Component > 0 {
		return "does not repeat"
	}
	switch in.field.MaxRepeats {
	case 1:
		return "does not repeat"
	case 0:
		return "unbounded"
	}
	return fmt.Sprintf("at most %d", in.field.MaxRepeats)
}

func (in info) lengthLabel() string {
	if !in.elemOK {
		return unknown
	}
	if in.length == 0 {
		return "none stated"
	}
	return fmt.Sprintf("%d", in.length)
}

// tableLabel renders "0001 Administrative Sex", "none" when the element is
// unconstrained, or the ID with [unknown] when the dictionary names a table
// it does not define.
func (in info) tableLabel() string {
	if !in.elemOK {
		return unknown
	}
	if in.table == "" {
		return "none"
	}
	if !in.tableOK {
		return in.table + " " + unknown
	}
	return in.table + " " + in.tableName
}
