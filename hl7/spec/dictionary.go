package spec

// Optionality is an HL7 usage code for a field or component. It is a defined
// string type so callers can switch on it. The embedded data only ever holds
// one of the six constants; the currently pinned upstream data uses O, R, and
// C, but the type — and the JSON schema — accept the full set so a future
// data pin or a site layer can use the others without a schema change.
type Optionality string

// The HL7 optionality codes.
const (
	// Optional means the element may be omitted.
	Optional Optionality = "O"
	// Required means the element must be present.
	Required Optionality = "R"
	// Conditional means presence depends on a condition stated in the standard.
	Conditional Optionality = "C"
	// BackwardCompatible means the element is retained for compatibility with
	// earlier versions.
	BackwardCompatible Optionality = "B"
	// NotUsed means the element is not used in this version.
	NotUsed Optionality = "X"
	// Withdrawn means the element was removed from the standard.
	Withdrawn Optionality = "W"
)

// IsValid reports whether the value is one of the six HL7 codes.
func (o Optionality) IsValid() bool {
	switch o {
	case Optional, Required, Conditional, BackwardCompatible, NotUsed, Withdrawn:
		return true
	}
	return false
}

// Field describes one field of a segment.
type Field struct {
	// Name is the field's descriptive name, such as "Patient Name".
	Name string `json:"name"`
	// DataType names a [DataType] in the same dictionary.
	DataType string `json:"dataType"`
	// Length is the maximum length the standard states, or 0 when it states
	// none.
	Length int `json:"length,omitempty"`
	// Optionality is the field's usage code.
	Optionality Optionality `json:"optionality"`
	// MaxRepeats is the maximum number of repetitions: 0 means unbounded, 1
	// means the field does not repeat, and n > 1 means at most n.
	MaxRepeats int `json:"maxRepeats"`
	// Table is the zero-padded four-digit ID of the coded table constraining
	// the field's values, or empty when there is none. The referenced table
	// is not always present in the dictionary: the upstream data names some
	// tables it does not define.
	Table string `json:"table,omitempty"`
}

// Repeats reports whether the field may repeat — true for any [Field.MaxRepeats]
// other than 1.
func (f Field) Repeats() bool { return f.MaxRepeats != 1 }

// Segment describes one segment: its name and its fields in field-number
// order, so Fields[0] is field 1.
type Segment struct {
	// Name is the segment's descriptive name, such as "Patient Identification".
	Name string `json:"name"`
	// Fields are the segment's field definitions; index i is field i+1.
	Fields []Field `json:"fields"`
}

// Component describes one component of a composite data type. Components do
// not repeat in HL7, so unlike [Field] there is no repetition count.
type Component struct {
	// Name is the component's descriptive name.
	Name string `json:"name"`
	// DataType names a [DataType] in the same dictionary.
	DataType string `json:"dataType"`
	// Length is the maximum length the standard states, or 0 when it states
	// none.
	Length int `json:"length,omitempty"`
	// Optionality is the component's usage code.
	Optionality Optionality `json:"optionality"`
	// Table is the zero-padded four-digit ID of the coded table constraining
	// the component's values, or empty when there is none.
	Table string `json:"table,omitempty"`
}

// DataType describes a data type. Composite types list their components in
// order; primitive types such as ST have none.
type DataType struct {
	// Name is the type's descriptive name, such as "Extended Person Name".
	Name string `json:"name"`
	// Components are the type's components in position order, empty for a
	// primitive type.
	Components []Component `json:"components"`
}

// TableEntry is one coded value of a [Table].
type TableEntry struct {
	// Code is the value as it appears in messages.
	Code string `json:"code"`
	// Description is the code's meaning.
	Description string `json:"description"`
}

// Table is a coded value set, identified by its zero-padded four-digit HL7
// table number.
type Table struct {
	// ID is the zero-padded four-digit table number, such as "0001".
	ID string `json:"id"`
	// Name is the table's descriptive name, such as "Administrative Sex".
	Name string `json:"name"`
	// Entries are the table's values in upstream order.
	Entries []TableEntry `json:"entries"`
}

// Lookup returns the entry whose code exactly equals code. Matching is
// case-sensitive and performs no normalization.
func (t Table) Lookup(code string) (TableEntry, bool) {
	for _, entry := range t.Entries {
		if entry.Code == code {
			return entry, true
		}
	}
	return TableEntry{}, false
}

// Dictionary is the complete definition set for one HL7 version. A
// dictionary returned by [Load] is shared by every caller and must be treated
// as immutable.
type Dictionary struct {
	// Version is the HL7 version this dictionary describes, such as "2.5.1".
	Version string `json:"version"`
	// Segments maps segment ID to definition.
	Segments map[string]Segment `json:"segments"`
	// DataTypes maps data type name to definition.
	DataTypes map[string]DataType `json:"dataTypes"`
	// Tables maps zero-padded table ID to definition.
	Tables map[string]Table `json:"tables"`
}
