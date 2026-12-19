package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7/spec"
)

func TestExtractBody(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"well-formed object", `{"a": 1}`, `{"a": 1}`, false},
		{"leading var and trailing export", "var x = {\n \"a\": {\"b\": 2}\n};\nmodule.exports = x;\n", "{\n \"a\": {\"b\": 2}\n}", false},
		{"no braces", "var x = 1;", "", true},
		{"close before open", "} then {", "", true},
		{"empty", "", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractBody([]byte(tc.input))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if string(got) != tc.want {
				t.Errorf("body = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOptionalityMapping(t *testing.T) {
	tests := []struct {
		opt     int
		want    spec.Optionality
		wantErr bool
	}{
		{1, spec.Optional, false},
		{2, spec.Required, false},
		{3, spec.Conditional, false},
		{0, "", true},
		{4, "", true},
		{-1, "", true},
	}
	for _, tc := range tests {
		got, err := optionality(tc.opt)
		if (err != nil) != tc.wantErr {
			t.Errorf("optionality(%d) error = %v, wantErr %v", tc.opt, err, tc.wantErr)
		}
		if got != tc.want {
			t.Errorf("optionality(%d) = %q, want %q", tc.opt, got, tc.want)
		}
	}
}

func TestTableID(t *testing.T) {
	tests := []struct {
		table   int
		want    string
		wantErr bool
	}{
		{0, "", false},
		{1, "0001", false},
		{396, "0396", false},
		{9999, "9999", false},
		{10000, "", true},
		{-3, "", true},
	}
	for _, tc := range tests {
		got, err := tableID(tc.table)
		if (err != nil) != tc.wantErr {
			t.Errorf("tableID(%d) error = %v, wantErr %v", tc.table, err, tc.wantErr)
		}
		if got != tc.want {
			t.Errorf("tableID(%d) = %q, want %q", tc.table, got, tc.want)
		}
	}
}

func intp(n int) *int { return &n }

func TestConvertField(t *testing.T) {
	tests := []struct {
		name  string
		input upstreamField
		want  spec.Field
	}{
		{
			name:  "non-repeating with length and table",
			input: upstreamField{Datatype: "ID", Desc: "Sex", Opt: 1, Rep: intp(1), Len: 1, Table: 1},
			want:  spec.Field{Name: "Sex", DataType: "ID", Length: 1, Optionality: spec.Optional, MaxRepeats: 1, Table: "0001"},
		},
		{
			name:  "unbounded repetition, no table",
			input: upstreamField{Datatype: "CX", Desc: "IDs", Opt: 2, Rep: intp(0), Len: 250},
			want:  spec.Field{Name: "IDs", DataType: "CX", Length: 250, Optionality: spec.Required, MaxRepeats: 0},
		},
		{
			name:  "bounded repetition",
			input: upstreamField{Datatype: "ST", Desc: "Bounded", Opt: 1, Rep: intp(3), Len: 10},
			want:  spec.Field{Name: "Bounded", DataType: "ST", Length: 10, Optionality: spec.Optional, MaxRepeats: 3},
		},
		{
			name:  "absent rep and len default",
			input: upstreamField{Datatype: "ST", Desc: "Component", Opt: 3},
			want:  spec.Field{Name: "Component", DataType: "ST", Optionality: spec.Conditional, MaxRepeats: 1},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := convertField(tc.input, "test")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("convertField = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestConvertFieldFatal(t *testing.T) {
	tests := []struct {
		name  string
		input upstreamField
		want  string
	}{
		{"unknown optionality", upstreamField{Opt: 7}, "optionality code 7"},
		{"table out of range", upstreamField{Opt: 1, Table: 12345}, "table number 12345"},
		{"negative length", upstreamField{Opt: 1, Len: -1}, "negative length"},
		{"negative repetition", upstreamField{Opt: 1, Rep: intp(-2)}, "negative repetition"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := convertField(tc.input, "2.5.1 segment PID field 8")
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "PID field 8") {
				t.Errorf("error %q should mention %q and the element", err, tc.want)
			}
		})
	}
}

// fixtureSegments and fixtureDataTypes are a tiny upstream-shaped lib tree.
const fixtureSegments = `var segments = {
    "MSH": {"desc": "Message Header", "fields": [
        {"datatype": "ST", "desc": "Field Separator", "opt": 2, "rep": 1, "len": 1},
        {"datatype": "CX", "desc": "IDs", "opt": 1, "rep": 0, "len": 20, "table": 1}
    ]},
    "PID": {"desc": "Patient Identification", "fields": [
        {"datatype": "ST", "desc": "Bounded", "opt": 1, "rep": 3, "len": 4, "table": 2}
    ]}
};
module.exports = segments;`

const fixtureDataTypes = `var fields = {
    "ST": {"desc": "String Data", "subfields": []},
    "CX": {"desc": "Extended Composite ID", "subfields": [
        {"datatype": "ST", "desc": "ID Number", "opt": 2, "rep": 1, "len": 15},
        {"datatype": "ST", "desc": "Check Digit", "opt": 3, "len": 1, "table": 61}
    ]}
};
module.exports = fields;`

func fixtureTables(marker string) string {
	return `var tables = {
    "1": {"desc": "Administrative Sex` + marker + `", "values": {"M": "Male", "F": "Female", "A": "Ambiguous"}},
    "2": {"desc": "Marital Status", "values": {"S": "Single"}}
};
module.exports = tables;`
}

// writeFixture builds a checkout-shaped tree. With shared tables it writes
// lib/tables.js; otherwise lib/<ver>/tables.js per version, each with a
// distinguishing marker so per-version output can be told apart.
func writeFixture(t *testing.T, shared bool) string {
	t.Helper()
	root := t.TempDir()
	must := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range versions {
		must(filepath.Join(root, "lib", version, "segments.js"), fixtureSegments)
		must(filepath.Join(root, "lib", version, "fields.js"), fixtureDataTypes)
		if !shared {
			must(filepath.Join(root, "lib", version, "tables.js"), fixtureTables(" "+version))
		}
	}
	if shared {
		must(filepath.Join(root, "lib", "tables.js"), fixtureTables(""))
	}
	return root
}

func decodeOutput(t *testing.T, data []byte) spec.Dictionary {
	t.Helper()
	var dict spec.Dictionary
	if err := json.Unmarshal(data, &dict); err != nil {
		t.Fatalf("decoding generated JSON: %v", err)
	}
	return dict
}

func TestGenerateSharedTables(t *testing.T) {
	root := writeFixture(t, true)
	files, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(versions)+1 {
		t.Fatalf("generated %d files, want %d", len(files), len(versions)+1)
	}
	var first map[string]spec.Table
	for _, version := range versions {
		dict := decodeOutput(t, files["hl7-"+version+".json"])
		if dict.Version != version {
			t.Errorf("version = %q, want %q", dict.Version, version)
		}
		if first == nil {
			first = dict.Tables
			continue
		}
		if !tablesEqual(first, dict.Tables) {
			t.Errorf("%s tables differ from the first version's; shared tables must be identical", version)
		}
	}
	dict := decodeOutput(t, files["hl7-2.5.1.json"])
	if got := dict.Tables["0001"].Name; got != "Administrative Sex" {
		t.Errorf("shared table name = %q", got)
	}
	notice := string(files["NOTICE.md"])
	if !strings.Contains(notice, "Tables are shared across versions") {
		t.Error("NOTICE.md must say tables are shared")
	}
}

func TestGeneratePerVersionTables(t *testing.T) {
	root := writeFixture(t, false)
	files, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range versions {
		dict := decodeOutput(t, files["hl7-"+version+".json"])
		if got, want := dict.Tables["0001"].Name, "Administrative Sex "+version; got != want {
			t.Errorf("%s table name = %q, want %q", version, got, want)
		}
	}
	notice := string(files["NOTICE.md"])
	if !strings.Contains(notice, "Tables are version-specific") {
		t.Error("NOTICE.md must say tables are per-version")
	}
}

func TestGenerateMissingTables(t *testing.T) {
	root := writeFixture(t, false)
	if err := os.Remove(filepath.Join(root, "lib", "2.4", "tables.js")); err != nil {
		t.Fatal(err)
	}
	_, err := generate(root)
	if err == nil || !strings.Contains(err.Error(), "2.4") {
		t.Errorf("expected an error naming the missing 2.4 tables file, got %v", err)
	}
}

func tablesEqual(a, b map[string]spec.Table) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func TestGeneratedContent(t *testing.T) {
	root := writeFixture(t, true)
	files, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	dict := decodeOutput(t, files["hl7-2.3.json"])

	msh := dict.Segments["MSH"]
	if msh.Name != "Message Header" || len(msh.Fields) != 2 {
		t.Fatalf("MSH = %+v", msh)
	}
	checks := []struct {
		name string
		got  any
		want any
	}{
		{"MSH-1 required", msh.Fields[0].Optionality, spec.Required},
		{"MSH-1 non-repeating", msh.Fields[0].MaxRepeats, 1},
		{"MSH-1 no table", msh.Fields[0].Table, ""},
		{"MSH-2 unbounded", msh.Fields[1].MaxRepeats, 0},
		{"MSH-2 table padded", msh.Fields[1].Table, "0001"},
		{"PID-1 bounded", dict.Segments["PID"].Fields[0].MaxRepeats, 3},
		{"ST primitive", len(dict.DataTypes["ST"].Components), 0},
		{"CX.1 required", dict.DataTypes["CX"].Components[0].Optionality, spec.Required},
		{"CX.2 conditional", dict.DataTypes["CX"].Components[1].Optionality, spec.Conditional},
		{"CX.2 table", dict.DataTypes["CX"].Components[1].Table, "0061"},
		{"table entry order", dict.Tables["0001"].Entries[0].Code, "M"},
		{"table entry order 2", dict.Tables["0001"].Entries[2].Code, "A"},
		{"table id", dict.Tables["0002"].ID, "0002"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}

	// Literal JSON shape: maxRepeats 0 must be present, length omitted when
	// absent, table omitted when none.
	raw := string(files["hl7-2.3.json"])
	for _, want := range []string{`"maxRepeats": 0`, `"maxRepeats": 1`, `"maxRepeats": 3`, `"optionality": "C"`} {
		if !strings.Contains(raw, want) {
			t.Errorf("output lacks %s", want)
		}
	}
	if strings.Contains(raw, `"table": ""`) || strings.Contains(raw, `"length": 0`) {
		t.Error("empty table or zero length must be omitted")
	}
	if !strings.HasSuffix(raw, "}\n") {
		t.Error("output must end with a single newline")
	}
	// Table 0061 is referenced by CX.2 but not defined: the dangling count
	// lands in the notice.
	if !strings.Contains(string(files["NOTICE.md"]), "2.3: 1;") {
		t.Errorf("NOTICE.md should report one dangling table reference for 2.3:\n%s", files["NOTICE.md"])
	}
}

func TestGenerateFatalOptionality(t *testing.T) {
	root := writeFixture(t, true)
	bad := strings.Replace(fixtureSegments, `"desc": "Bounded", "opt": 1`, `"desc": "Bounded", "opt": 9`, 1)
	if err := os.WriteFile(filepath.Join(root, "lib", "2.4", "segments.js"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := generate(root)
	if err == nil {
		t.Fatal("expected generation to fail on optionality 9")
	}
	for _, want := range []string{"2.4", "PID", "field 1", "optionality code 9"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err, want)
		}
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	root := writeFixture(t, true)
	first, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	for name := range first {
		if !bytes.Equal(first[name], second[name]) {
			t.Errorf("%s differs between two runs", name)
		}
	}
}

func TestNoticeContent(t *testing.T) {
	root := writeFixture(t, true)
	files, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	notice := string(files["NOTICE.md"])
	for _, want := range []string{
		"The MIT License (MIT)",
		"Copyright (c) 2015 Fernando Serrano",
		upstreamURL,
		Commit,
		"registered trademarks of Health Level Seven",
		"tools/gendict",
		"3 → `C`",
	} {
		if !strings.Contains(notice, want) {
			t.Errorf("NOTICE.md lacks %q", want)
		}
	}
	if strings.Contains(notice, "convert_dictionary") {
		t.Error("NOTICE.md must not reference the retired Python converter")
	}
}

func TestRunWritesAndChecks(t *testing.T) {
	root := writeFixture(t, true)
	out := filepath.Join(t.TempDir(), "data")
	var stdout, stderr bytes.Buffer

	// Missing -src writes nothing.
	if err := run([]string{"-out", out}, &stdout, &stderr); err == nil {
		t.Fatal("run without -src must fail")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("run without -src must write nothing, stat err = %v", err)
	}

	// A bad path is named in the error and writes nothing.
	err := run([]string{"-src", "/definitely/not/here", "-out", out}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "/definitely/not/here") {
		t.Fatalf("run with a missing checkout: err = %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("run with a missing checkout must write nothing, stat err = %v", err)
	}

	// The fixture is not a git checkout, so the pin check fails unless
	// skipped.
	if err := run([]string{"-src", root, "-out", out}, &stdout, &stderr); err == nil {
		t.Fatal("run on an unpinned tree must fail without -allow-unpinned")
	}

	// -check against an empty out dir reports every file missing.
	err = run([]string{"-src", root, "-out", out, "-allow-unpinned", "-check"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "(missing)") {
		t.Fatalf("-check against nothing: err = %v", err)
	}

	// Generation writes all six files and -check then passes.
	if err := run([]string{"-src", root, "-out", out, "-allow-unpinned"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(versions)+1 {
		t.Errorf("wrote %d files, want %d", len(entries), len(versions)+1)
	}
	if err := run([]string{"-src", root, "-out", out, "-allow-unpinned", "-check"}, &stdout, &stderr); err != nil {
		t.Errorf("-check after generation: %v", err)
	}

	// Drift is detected and named.
	if err := os.WriteFile(filepath.Join(out, "hl7-2.5.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = run([]string{"-src", root, "-out", out, "-allow-unpinned", "-check"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "hl7-2.5.json (differs)") {
		t.Errorf("-check after drift: err = %v", err)
	}
}

// TestPinnedCheckoutMatchesCommittedData is the drift check against the real
// upstream. It needs a checkout, so it runs only when HL7_DICTIONARY_SRC
// points at one; CI without the checkout skips it.
func TestPinnedCheckoutMatchesCommittedData(t *testing.T) {
	src := os.Getenv("HL7_DICTIONARY_SRC")
	if src == "" {
		t.Skip("HL7_DICTIONARY_SRC not set; skipping drift check against the pinned upstream checkout")
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-src", src, "-out", "../../hl7/spec/data", "-check"}, &stdout, &stderr); err != nil {
		t.Fatalf("committed data drifts from the pinned upstream: %v\n%s", err, stdout.String())
	}
}

// TestCommittedNoticeIsPinned checks the committed data/NOTICE.md against
// the tool's own pin and attribution requirements. It needs no checkout.
func TestCommittedNoticeIsPinned(t *testing.T) {
	notice, err := os.ReadFile("../../hl7/spec/data/NOTICE.md")
	if err != nil {
		t.Fatalf("reading committed NOTICE.md: %v", err)
	}
	for _, want := range []string{Commit, upstreamURL, "The MIT License (MIT)", "Fernando Serrano", "Health Level Seven"} {
		if !strings.Contains(string(notice), want) {
			t.Errorf("committed NOTICE.md lacks %q", want)
		}
	}
}
