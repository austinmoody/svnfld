package spec

import (
	"embed"
	"encoding/json"
	"fmt"
	"sync"
)

// embedded holds the generated dictionary files. They are decoded lazily, so
// importing the package costs nothing until a version is first loaded.
//
//go:embed data/*.json
var embedded embed.FS

// versions are the shipped HL7 versions in ascending order.
var versions = [...]string{"2.3", "2.3.1", "2.4", "2.5", "2.5.1"}

// Versions returns the shipped HL7 versions in ascending order:
// 2.3, 2.3.1, 2.4, 2.5, 2.5.1. The returned slice is a fresh copy.
func Versions() []string {
	out := make([]string, len(versions))
	copy(out, versions[:])
	return out
}

// isShipped reports whether version names an embedded dictionary.
func isShipped(version string) bool {
	for _, v := range versions {
		if v == version {
			return true
		}
	}
	return false
}

// loaded caches each version's decoded dictionary. Decoding happens at most
// once per version, on first request.
var loaded = func() map[string]*loadedVersion {
	m := make(map[string]*loadedVersion, len(versions))
	for _, v := range versions {
		m[v] = &loadedVersion{}
	}
	return m
}()

// loadedVersion is one cache slot.
type loadedVersion struct {
	once sync.Once
	dict *Dictionary
	err  error
}

// Load returns the dictionary for a shipped version, decoding it on first use
// and returning the same pointer thereafter. The dictionary is shared and
// must be treated as immutable. Any string that is not one of [Versions]
// yields an error and a nil dictionary.
func Load(version string) (*Dictionary, error) {
	slot, ok := loaded[version]
	if !ok {
		return nil, fmt.Errorf("hl7 version %q is not shipped; available: %v", version, versions)
	}
	slot.once.Do(func() {
		data, err := embedded.ReadFile("data/hl7-" + version + ".json")
		if err != nil {
			slot.err = fmt.Errorf("reading embedded dictionary %s: %w", version, err)
			return
		}
		var dict Dictionary
		if err := json.Unmarshal(data, &dict); err != nil {
			slot.err = fmt.Errorf("decoding embedded dictionary %s: %w", version, err)
			return
		}
		slot.dict = &dict
	})
	return slot.dict, slot.err
}

// Segment returns the definition of the segment with the given ID. Matching
// is exact and case-sensitive. Every lookup method reports not-found on a
// nil *Dictionary, so a nil pointer stored in a [Layer] is harmless.
func (d *Dictionary) Segment(id string) (Segment, bool) {
	if d == nil {
		return Segment{}, false
	}
	seg, ok := d.Segments[id]
	return seg, ok
}

// Field returns the definition of field number in the given segment, where
// number is the 1-based HL7 field number. It reports not-found for an
// unknown segment and for a number outside 1..len(fields).
func (d *Dictionary) Field(segmentID string, number int) (Field, bool) {
	if d == nil {
		return Field{}, false
	}
	seg, ok := d.Segments[segmentID]
	if !ok || number < 1 || number > len(seg.Fields) {
		return Field{}, false
	}
	return seg.Fields[number-1], true
}

// Describe is [Dictionary.Field] under the name downstream tools use: it
// answers "what is field number of this segment" in one call.
func (d *Dictionary) Describe(segmentID string, number int) (Field, bool) {
	return d.Field(segmentID, number)
}

// DataType returns the definition of the named data type. Matching is exact
// and case-sensitive.
func (d *Dictionary) DataType(name string) (DataType, bool) {
	if d == nil {
		return DataType{}, false
	}
	dt, ok := d.DataTypes[name]
	return dt, ok
}

// Table returns the coded table with the given zero-padded four-digit ID.
// Matching is exact: "1" does not find "0001".
func (d *Dictionary) Table(id string) (Table, bool) {
	if d == nil {
		return Table{}, false
	}
	table, ok := d.Tables[id]
	return table, ok
}
