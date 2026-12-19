package spec

import (
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	want := []string{"2.3", "2.3.1", "2.4", "2.5", "2.5.1"}
	got := Versions()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Versions() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if Versions()[0] != "2.3" {
		t.Error("Versions() must return a copy")
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		version string
		wantErr bool
	}{
		{"shipped 2.3", "2.3", false},
		{"shipped 2.3.1", "2.3.1", false},
		{"shipped 2.4", "2.4", false},
		{"shipped 2.5", "2.5", false},
		{"shipped 2.5.1", "2.5.1", false},
		{"unshipped 2.6", "2.6", true},
		{"unshipped 2.7", "2.7", true},
		{"empty", "", true},
		{"prefixed", "v2.5.1", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dict, err := Load(tc.version)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if dict != nil {
					t.Error("an error must come with a nil dictionary")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load(%q): %v", tc.version, err)
			}
			if dict.Version != tc.version {
				t.Errorf("Version = %q, want %q", dict.Version, tc.version)
			}
			if len(dict.Segments) == 0 || len(dict.DataTypes) == 0 || len(dict.Tables) == 0 {
				t.Errorf("dictionary %s is missing content: %d segments, %d types, %d tables",
					tc.version, len(dict.Segments), len(dict.DataTypes), len(dict.Tables))
			}
		})
	}
}

func TestLoadIsCached(t *testing.T) {
	a, err := Load("2.5.1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Load("2.5.1")
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Error("two loads of the same version must return the same pointer")
	}
	other, err := Load("2.4")
	if err != nil {
		t.Fatal(err)
	}
	if other == a {
		t.Error("different versions must not share a dictionary")
	}
}

func mustLoad(t testing.TB, version string) *Dictionary {
	t.Helper()
	dict, err := Load(version)
	if err != nil {
		t.Fatalf("Load(%q): %v", version, err)
	}
	return dict
}

func TestSegmentLookup(t *testing.T) {
	dict := mustLoad(t, "2.5.1")
	tests := []struct {
		id       string
		wantName string
		wantOK   bool
	}{
		{"PID", "Patient Identification", true},
		{"MSH", "Message Header", true},
		{"RXA", "Pharmacy/Treatment Administration", true},
		{"ZZZ", "", false},
		{"zzz", "", false},
		{"pid", "", false},
		{"", "", false},
		{"PID ", "", false},
	}
	for _, tc := range tests {
		t.Run("segment "+tc.id, func(t *testing.T) {
			seg, ok := dict.Segment(tc.id)
			if ok != tc.wantOK {
				t.Fatalf("Segment(%q) found = %v, want %v", tc.id, ok, tc.wantOK)
			}
			if seg.Name != tc.wantName {
				t.Errorf("Segment(%q).Name = %q, want %q", tc.id, seg.Name, tc.wantName)
			}
		})
	}
}

func TestFieldLookup(t *testing.T) {
	dict := mustLoad(t, "2.5.1")
	tests := []struct {
		name    string
		segment string
		number  int
		want    Field
		wantOK  bool
	}{
		{
			name: "PID-5 patient name", segment: "PID", number: 5, wantOK: true,
			want: Field{Name: "Patient Name", DataType: "XPN", Length: 250, Optionality: Required, MaxRepeats: 0},
		},
		{
			name: "PID-3 identifier list", segment: "PID", number: 3, wantOK: true,
			want: Field{Name: "Patient Identifier List", DataType: "CX", Length: 250, Optionality: Required, MaxRepeats: 0},
		},
		{
			name: "MSH-9 required", segment: "MSH", number: 9, wantOK: true,
			want: Field{Name: "Message Type", DataType: "MSG", Length: 15, Optionality: Required, MaxRepeats: 1},
		},
		{
			name: "MSH-10 non-repeating", segment: "MSH", number: 10, wantOK: true,
			want: Field{Name: "Message Control ID", DataType: "ST", Length: 20, Optionality: Required, MaxRepeats: 1},
		},
		{
			name: "MSH-12 version", segment: "MSH", number: 12, wantOK: true,
			want: Field{Name: "Version ID", DataType: "VID", Length: 60, Optionality: Required, MaxRepeats: 1},
		},
		{
			name: "PID-8 with table", segment: "PID", number: 8, wantOK: true,
			want: Field{Name: "Administrative Sex", DataType: "IS", Length: 1, Optionality: Optional, MaxRepeats: 1, Table: "0001"},
		},
		{
			name: "RXA-5 administered code", segment: "RXA", number: 5, wantOK: true,
			want: Field{Name: "Administered Code", DataType: "CE", Length: 250, Optionality: Required, MaxRepeats: 1, Table: "0292"},
		},
		{name: "PID field 0", segment: "PID", number: 0},
		{name: "PID field -1", segment: "PID", number: -1},
		{name: "PID field 999", segment: "PID", number: 999},
		{name: "unknown segment", segment: "ZZZ", number: 1},
		{name: "Z-segment via Describe", segment: "ZIS", number: 1},
		{name: "lower-case segment", segment: "pid", number: 5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := dict.Field(tc.segment, tc.number)
			if ok != tc.wantOK {
				t.Fatalf("Field(%q, %d) found = %v, want %v", tc.segment, tc.number, ok, tc.wantOK)
			}
			if got != tc.want {
				t.Errorf("Field(%q, %d) = %+v, want %+v", tc.segment, tc.number, got, tc.want)
			}
			described, describedOK := dict.Describe(tc.segment, tc.number)
			if describedOK != ok || described != got {
				t.Error("Describe must answer exactly as Field does")
			}
		})
	}

	if field, _ := dict.Field("PID", 5); !field.Repeats() {
		t.Error("PID-5 must report Repeats() true")
	}
	if field, _ := dict.Field("MSH", 10); field.Repeats() {
		t.Error("MSH-10 must report Repeats() false")
	}
	if field, _ := dict.Field("PID", 3); field.MaxRepeats != 0 || !field.Repeats() {
		t.Error("PID-3 must be unbounded")
	}
}

func TestDataTypeLookup(t *testing.T) {
	dict := mustLoad(t, "2.5.1")

	xpn, ok := dict.DataType("XPN")
	if !ok {
		t.Fatal("XPN not found")
	}
	if xpn.Name != "Extended Person Name" || len(xpn.Components) == 0 {
		t.Fatalf("XPN = %+v", xpn)
	}
	if first := xpn.Components[0]; first.Name != "Family Name" || first.DataType != "FN" {
		t.Errorf("XPN.1 = %+v, want Family Name / FN", first)
	}
	fn, ok := dict.DataType(xpn.Components[0].DataType)
	if !ok {
		t.Fatal("FN not found while walking XPN")
	}
	if len(fn.Components) == 0 || fn.Components[0].DataType != "ST" {
		t.Errorf("FN.1 = %+v, want type ST", fn.Components)
	}
	st, ok := dict.DataType("ST")
	if !ok {
		t.Fatal("ST not found")
	}
	if len(st.Components) != 0 {
		t.Errorf("ST has %d components, want 0 (primitive)", len(st.Components))
	}

	for _, missing := range []string{"NOPE", "xpn", "", "XPN "} {
		if _, ok := dict.DataType(missing); ok {
			t.Errorf("DataType(%q) should not be found", missing)
		}
	}

	// A conditional component from the opt-3 mapping.
	hd, ok := dict.DataType("HD")
	if !ok {
		t.Fatal("HD not found")
	}
	if got := hd.Components[1].Optionality; got != Conditional {
		t.Errorf("HD.2 optionality = %q, want C", got)
	}
}

func TestTableLookup(t *testing.T) {
	dict := mustLoad(t, "2.5.1")

	sex, ok := dict.Table("0001")
	if !ok {
		t.Fatal("table 0001 not found")
	}
	if sex.ID != "0001" || sex.Name != "Administrative Sex" {
		t.Errorf("table 0001 = %+v", sex)
	}
	tests := []struct {
		code   string
		want   string
		wantOK bool
	}{
		{"F", "Female", true},
		{"M", "Male", true},
		{"f", "", false},
		{"ZZ", "", false},
		{"", "", false},
	}
	for _, tc := range tests {
		t.Run("code "+tc.code, func(t *testing.T) {
			entry, ok := sex.Lookup(tc.code)
			if ok != tc.wantOK {
				t.Fatalf("Lookup(%q) found = %v, want %v", tc.code, ok, tc.wantOK)
			}
			if entry.Description != tc.want {
				t.Errorf("Lookup(%q) = %q, want %q", tc.code, entry.Description, tc.want)
			}
		})
	}

	for _, missing := range []string{"9999", "1", "01", "", "0001 "} {
		if _, ok := dict.Table(missing); ok {
			t.Errorf("Table(%q) should not be found", missing)
		}
	}
}

// TestEmbeddedDataInvariants is the schema enforcer for the generated files
// (design D7). If a future regeneration breaks one of these, the failing
// subtest names the invariant:
//
//   - "optionality": a field or component carries a code outside O R C B X W
//   - "data type resolves": a field or component names an undefined type
//   - "table well-formed": a table reference is not four digits
//   - "dangling tables recorded": the count of referenced-but-undefined
//     tables no longer matches what data/NOTICE.md states
//   - "MSH fields": MSH has fewer than 12 fields
//   - "table ids": a table's map key and ID disagree or entries are absent
//   - "tables shared": the table set differs between versions
func TestEmbeddedDataInvariants(t *testing.T) {
	notice, err := os.ReadFile("data/NOTICE.md")
	if err != nil {
		t.Fatalf("reading data/NOTICE.md: %v", err)
	}
	if !strings.Contains(string(notice), "Tables are shared across versions") {
		t.Error("NOTICE.md must state that tables are shared; if upstream changed, update this test's cross-version check")
	}

	var reference *Dictionary
	for _, version := range Versions() {
		dict := mustLoad(t, version)
		t.Run(version, func(t *testing.T) {
			dangling := map[string]bool{}
			checkRef := func(where string, dataType string, opt Optionality, table string) {
				t.Helper()
				if !opt.IsValid() {
					t.Errorf("optionality: %s has %q", where, opt)
				}
				if _, ok := dict.DataTypes[dataType]; !ok {
					t.Errorf("data type resolves: %s names undefined type %q", where, dataType)
				}
				if table != "" {
					if len(table) != 4 || strings.Trim(table, "0123456789") != "" {
						t.Errorf("table well-formed: %s references %q", where, table)
					}
					if _, ok := dict.Tables[table]; !ok {
						dangling[table] = true
					}
				}
			}
			for id, seg := range dict.Segments {
				for i, f := range seg.Fields {
					checkRef(id+"-"+strconv.Itoa(i+1), f.DataType, f.Optionality, f.Table)
				}
			}
			for name, dt := range dict.DataTypes {
				for i, c := range dt.Components {
					checkRef(name+"."+strconv.Itoa(i+1), c.DataType, c.Optionality, c.Table)
				}
			}
			t.Logf("%s: %d distinct referenced tables are not defined upstream", version, len(dangling))
			if !strings.Contains(string(notice), version+": "+strconv.Itoa(len(dangling))+";") {
				t.Errorf("dangling tables recorded: NOTICE.md does not state %s: %d; regenerate NOTICE.md", version, len(dangling))
			}

			msh, ok := dict.Segments["MSH"]
			if !ok || len(msh.Fields) < 12 {
				t.Errorf("MSH fields: MSH has %d fields, want at least 12", len(msh.Fields))
			}

			for id, table := range dict.Tables {
				if table.ID != id {
					t.Errorf("table ids: key %q holds table with ID %q", id, table.ID)
				}
				if len(table.Entries) == 0 {
					t.Errorf("table ids: table %s has no entries", id)
				}
			}

			if reference == nil {
				reference = dict
				return
			}
			if !reflect.DeepEqual(reference.Tables["0001"], dict.Tables["0001"]) {
				t.Errorf("tables shared: table 0001 differs between %s and %s", reference.Version, version)
			}
			if !reflect.DeepEqual(reference.Tables, dict.Tables) {
				t.Errorf("tables shared: full table set differs between %s and %s", reference.Version, version)
			}
		})
	}
}
