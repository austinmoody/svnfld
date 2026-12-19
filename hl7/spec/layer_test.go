package spec

import "testing"

// memoryLayer is an in-memory test layer: a few segments, fields, types, and
// tables held directly, standing in for a future site layer.
type memoryLayer struct {
	segments  map[string]Segment
	fields    map[string]map[int]Field
	dataTypes map[string]DataType
	tables    map[string]Table
}

func (l *memoryLayer) Segment(id string) (Segment, bool) {
	seg, ok := l.segments[id]
	return seg, ok
}

func (l *memoryLayer) Field(segmentID string, number int) (Field, bool) {
	if fields, ok := l.fields[segmentID]; ok {
		if f, ok := fields[number]; ok {
			return f, true
		}
	}
	// A segment this layer defines outright answers from its field list.
	seg, ok := l.segments[segmentID]
	if !ok || number < 1 || number > len(seg.Fields) {
		return Field{}, false
	}
	return seg.Fields[number-1], true
}

func (l *memoryLayer) DataType(name string) (DataType, bool) {
	dt, ok := l.dataTypes[name]
	return dt, ok
}

func (l *memoryLayer) Table(id string) (Table, bool) {
	table, ok := l.tables[id]
	return table, ok
}

func TestDictionaryIsLayer(t *testing.T) {
	var layer Layer = mustLoad(t, "2.5.1")
	direct := mustLoad(t, "2.5.1")

	if a, ok := layer.Segment("PID"); !ok || a.Name != "Patient Identification" {
		t.Error("Layer.Segment differs from direct call")
	}
	a, aok := layer.Field("PID", 5)
	b, bok := direct.Field("PID", 5)
	if aok != bok || a != b {
		t.Error("Layer.Field differs from direct call")
	}
	if dt, ok := layer.DataType("XPN"); !ok || dt.Name != "Extended Person Name" {
		t.Error("Layer.DataType differs from direct call")
	}
	if table, ok := layer.Table("0001"); !ok || table.Name != "Administrative Sex" {
		t.Error("Layer.Table differs from direct call")
	}
}

func TestResolver(t *testing.T) {
	base := mustLoad(t, "2.5.1")
	site := &memoryLayer{
		segments: map[string]Segment{
			"ZIS": {Name: "Immunization Site Extension", Fields: []Field{
				{Name: "Site Code", DataType: "ST", Optionality: Optional, MaxRepeats: 1},
			}},
		},
		fields: map[string]map[int]Field{
			"PID": {5: {Name: "Local Name", DataType: "XPN", Optionality: Optional, MaxRepeats: 1}},
		},
		dataTypes: map[string]DataType{
			"ZDT": {Name: "Local Type"},
		},
		tables: map[string]Table{
			"0001": {ID: "0001", Name: "Local Sex", Entries: []TableEntry{{Code: "X", Description: "Local"}}},
		},
	}

	t.Run("shadowing and fall-through", func(t *testing.T) {
		r := NewResolver(site, base)
		if f, ok := r.Describe("PID", 5); !ok || f.Name != "Local Name" {
			t.Errorf("PID-5 = %+v, %v; want the site layer's Local Name", f, ok)
		}
		if f, ok := r.Describe("PID", 3); !ok || f.Name != "Patient Identifier List" {
			t.Errorf("PID-3 = %+v, %v; want fall-through to base", f, ok)
		}
		if f, ok := r.Field("PID", 5); !ok || f.Name != "Local Name" {
			t.Error("Field must agree with Describe")
		}
		// The site layer shadows a single field without redefining PID, so
		// the segment itself still comes from the base.
		if seg, ok := r.Segment("PID"); !ok || seg.Name != "Patient Identification" {
			t.Errorf("PID segment = %+v, %v; want base definition", seg, ok)
		}
		if dt, ok := r.DataType("ZDT"); !ok || dt.Name != "Local Type" {
			t.Error("site data type not found")
		}
		if dt, ok := r.DataType("XPN"); !ok || dt.Name != "Extended Person Name" {
			t.Error("base data type not found through resolver")
		}
		if table, ok := r.Table("0001"); !ok || table.Name != "Local Sex" {
			t.Error("site table must shadow base table 0001")
		}
		if table, ok := r.Table("0002"); !ok || table.Name != "Marital Status" {
			t.Error("base table must be reachable through resolver")
		}
	})

	t.Run("order matters", func(t *testing.T) {
		r := NewResolver(base, site)
		if f, ok := r.Describe("PID", 5); !ok || f.Name != "Patient Name" {
			t.Errorf("with base first, PID-5 = %+v; want base's Patient Name", f)
		}
		if _, ok := r.Segment("ZIS"); !ok {
			t.Error("ZIS must still be found from the later site layer")
		}
	})

	t.Run("Z-segment from layer", func(t *testing.T) {
		r := NewResolver(site, base)
		if seg, ok := r.Segment("ZIS"); !ok || seg.Name != "Immunization Site Extension" {
			t.Errorf("ZIS = %+v, %v", seg, ok)
		}
		if f, ok := r.Describe("ZIS", 1); !ok || f.Name != "Site Code" {
			t.Errorf("ZIS-1 = %+v, %v", f, ok)
		}
		if _, ok := base.Describe("ZIS", 1); ok {
			t.Error("the base must not know ZIS")
		}
		if _, ok := r.Describe("ZIS", 2); ok {
			t.Error("ZIS-2 is undefined everywhere")
		}
	})

	t.Run("empty resolver", func(t *testing.T) {
		r := NewResolver()
		if _, ok := r.Describe("MSH", 9); ok {
			t.Error("empty resolver must not find MSH-9")
		}
		if _, ok := r.Segment("MSH"); ok {
			t.Error("empty resolver must not find MSH")
		}
		if _, ok := r.DataType("ST"); ok {
			t.Error("empty resolver must not find ST")
		}
		if _, ok := r.Table("0001"); ok {
			t.Error("empty resolver must not find 0001")
		}
	})

	t.Run("nil layer skipped", func(t *testing.T) {
		r := NewResolver(nil, site, nil, base, nil)
		if f, ok := r.Describe("PID", 5); !ok || f.Name != "Local Name" {
			t.Errorf("PID-5 through nils = %+v, %v", f, ok)
		}
		if f, ok := r.Describe("MSH", 9); !ok || f.Name != "Message Type" {
			t.Errorf("MSH-9 through nils = %+v, %v", f, ok)
		}
		var typed *Dictionary
		r = NewResolver(typed, site)
		if _, ok := r.Describe("MSH", 9); ok {
			t.Error("a nil *Dictionary contributes nothing")
		}
	})

	t.Run("resolvers nest", func(t *testing.T) {
		inner := NewResolver(site)
		var asLayer Layer = inner
		outer := NewResolver(asLayer, base)
		if f, ok := outer.Describe("PID", 5); !ok || f.Name != "Local Name" {
			t.Error("nested resolver must answer through the inner one")
		}
	})
}
