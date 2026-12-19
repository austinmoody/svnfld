package spec

import (
	"encoding/json"
	"testing"
)

func TestOptionalityIsValid(t *testing.T) {
	tests := []struct {
		value Optionality
		want  bool
	}{
		{Optional, true},
		{Required, true},
		{Conditional, true},
		{BackwardCompatible, true},
		{NotUsed, true},
		{Withdrawn, true},
		{"", false},
		{"o", false},
		{"OR", false},
		{"Z", false},
	}
	for _, tc := range tests {
		t.Run(string(tc.value), func(t *testing.T) {
			if got := tc.value.IsValid(); got != tc.want {
				t.Errorf("Optionality(%q).IsValid() = %v, want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestFieldRepeats(t *testing.T) {
	tests := []struct {
		name       string
		maxRepeats int
		want       bool
	}{
		{"unbounded", 0, true},
		{"non-repeating", 1, false},
		{"bounded", 3, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Field{MaxRepeats: tc.maxRepeats}).Repeats(); got != tc.want {
				t.Errorf("Repeats() with MaxRepeats %d = %v, want %v", tc.maxRepeats, got, tc.want)
			}
		})
	}
}

// minimalJSON is a hand-written document in the schema gendict emits and Load
// decodes (design D2).
const minimalJSON = `{
  "version": "9.9",
  "segments": {
    "PID": {
      "name": "Patient Identification",
      "fields": [
        {"name": "Set ID", "dataType": "SI", "length": 4, "optionality": "O", "maxRepeats": 1},
        {"name": "Patient Name", "dataType": "XPN", "optionality": "R", "maxRepeats": 0, "table": "0001"}
      ]
    }
  },
  "dataTypes": {
    "SI": {"name": "Sequence ID", "components": []},
    "XPN": {
      "name": "Extended Person Name",
      "components": [
        {"name": "Family Name", "dataType": "ST", "length": 194, "optionality": "O"},
        {"name": "Name Type", "dataType": "ID", "optionality": "C", "table": "0200"}
      ]
    },
    "ST": {"name": "String", "components": []},
    "ID": {"name": "Coded ID", "components": []}
  },
  "tables": {
    "0001": {"id": "0001", "name": "Administrative Sex", "entries": [
      {"code": "F", "description": "Female"},
      {"code": "M", "description": "Male"}
    ]}
  }
}`

func TestSchemaRoundTrip(t *testing.T) {
	var dict Dictionary
	if err := json.Unmarshal([]byte(minimalJSON), &dict); err != nil {
		t.Fatalf("decoding minimal document: %v", err)
	}

	checks := []struct {
		name string
		got  any
		want any
	}{
		{"version", dict.Version, "9.9"},
		{"segment name", dict.Segments["PID"].Name, "Patient Identification"},
		{"field count", len(dict.Segments["PID"].Fields), 2},
		{"field 1 length", dict.Segments["PID"].Fields[0].Length, 4},
		{"field 1 maxRepeats", dict.Segments["PID"].Fields[0].MaxRepeats, 1},
		{"field 1 table omitted", dict.Segments["PID"].Fields[0].Table, ""},
		{"field 2 length omitted", dict.Segments["PID"].Fields[1].Length, 0},
		{"field 2 maxRepeats", dict.Segments["PID"].Fields[1].MaxRepeats, 0},
		{"field 2 optionality", dict.Segments["PID"].Fields[1].Optionality, Required},
		{"field 2 table", dict.Segments["PID"].Fields[1].Table, "0001"},
		{"component name", dict.DataTypes["XPN"].Components[0].Name, "Family Name"},
		{"component optionality", dict.DataTypes["XPN"].Components[1].Optionality, Conditional},
		{"component table", dict.DataTypes["XPN"].Components[1].Table, "0200"},
		{"primitive components", len(dict.DataTypes["ST"].Components), 0},
		{"table id", dict.Tables["0001"].ID, "0001"},
		{"table entries", len(dict.Tables["0001"].Entries), 2},
		{"table entry", dict.Tables["0001"].Entries[0].Description, "Female"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}

	// Re-encoding and decoding again must reproduce the same structure, and
	// the omitempty tags must drop zero length/table while keeping
	// maxRepeats: 0 and every optionality literal.
	encoded, err := json.Marshal(dict)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}
	var again Dictionary
	if err := json.Unmarshal(encoded, &again); err != nil {
		t.Fatalf("decoding re-encoded document: %v", err)
	}
	reencoded, err := json.Marshal(again)
	if err != nil {
		t.Fatalf("re-encoding: %v", err)
	}
	if string(encoded) != string(reencoded) {
		t.Errorf("round trip is not stable:\n%s\n%s", encoded, reencoded)
	}

	var raw map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatal(err)
	}
	fields := raw["segments"].(map[string]any)["PID"].(map[string]any)["fields"].([]any)
	first := fields[0].(map[string]any)
	second := fields[1].(map[string]any)
	if _, ok := first["table"]; ok {
		t.Error("empty table must be omitted from JSON")
	}
	if _, ok := second["length"]; ok {
		t.Error("zero length must be omitted from JSON")
	}
	if v, ok := second["maxRepeats"]; !ok || v != float64(0) {
		t.Errorf("maxRepeats 0 must be emitted literally, got %v (present %v)", v, ok)
	}
	if _, ok := first["optionality"]; !ok {
		t.Error("optionality must always be emitted")
	}
}
