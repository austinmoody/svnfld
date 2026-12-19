package spec

// Layer is the unit of dictionary lookup. The embedded [Dictionary] is one;
// a later change may add site-specific layers that define Z-segments or
// annotate base fields. Every method reports not-found with a false second
// result rather than an error, because an element the layer does not know
// is a normal outcome.
//
// This interface is stable. A new kind of lookup would be a new interface,
// not a new method here.
type Layer interface {
	// Segment returns the segment definition for an ID.
	Segment(id string) (Segment, bool)
	// Field returns the definition of a 1-based field number in a segment.
	Field(segmentID string, number int) (Field, bool)
	// DataType returns the data type definition for a name.
	DataType(name string) (DataType, bool)
	// Table returns the coded table for a zero-padded four-digit ID.
	Table(id string) (Table, bool)
}

// A loaded dictionary is a layer.
var _ Layer = (*Dictionary)(nil)

// Resolver consults an ordered stack of layers and answers each lookup from
// the first layer that knows the element. Earlier layers shadow later ones,
// and field lookup is delegated per field rather than per segment, so a
// layer can override a single field of a base segment without redefining
// the segment. A Resolver is itself a [Layer], so resolvers nest.
type Resolver struct {
	layers []Layer
}

// A resolver is a layer.
var _ Layer = (*Resolver)(nil)

// NewResolver builds a resolver over layers in precedence order: the first
// argument is asked first. Nil layers are skipped. With no layers every
// lookup reports not-found.
func NewResolver(layers ...Layer) *Resolver {
	kept := make([]Layer, 0, len(layers))
	for _, layer := range layers {
		if layer != nil {
			kept = append(kept, layer)
		}
	}
	return &Resolver{layers: kept}
}

// Segment returns the first layer's definition of the segment.
func (r *Resolver) Segment(id string) (Segment, bool) {
	for _, layer := range r.layers {
		if seg, ok := layer.Segment(id); ok {
			return seg, true
		}
	}
	return Segment{}, false
}

// Field returns the first layer's definition of the field.
func (r *Resolver) Field(segmentID string, number int) (Field, bool) {
	for _, layer := range r.layers {
		if field, ok := layer.Field(segmentID, number); ok {
			return field, true
		}
	}
	return Field{}, false
}

// Describe is [Resolver.Field], matching [Dictionary.Describe].
func (r *Resolver) Describe(segmentID string, number int) (Field, bool) {
	return r.Field(segmentID, number)
}

// DataType returns the first layer's definition of the data type.
func (r *Resolver) DataType(name string) (DataType, bool) {
	for _, layer := range r.layers {
		if dt, ok := layer.DataType(name); ok {
			return dt, true
		}
	}
	return DataType{}, false
}

// Table returns the first layer's definition of the table.
func (r *Resolver) Table(id string) (Table, bool) {
	for _, layer := range r.layers {
		if table, ok := layer.Table(id); ok {
			return table, true
		}
	}
	return Table{}, false
}
