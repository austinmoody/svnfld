// Command gendict regenerates the embedded HL7 dictionaries in hl7/spec/data
// from a local checkout of github.com/fernandojsg/hl7-dictionary.
//
// It is run by hand, never at build or test time, and needs no network: point
// -src at a checkout and the tool verifies the checkout is at the pinned
// [Commit] before converting. With -check it regenerates in memory and exits
// non-zero if the committed files differ.
//
//	go run ./tools/gendict -src /path/to/hl7-dictionary [-out hl7/spec/data] [-check]
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/austinmoody/svnfld/hl7/spec"
)

// Commit is the hl7-dictionary commit the embedded data is generated from.
const Commit = "ccdca7ee3b8cb58f0c1d46d44c406f96cc1046a9"

// upstreamURL is the repository the data comes from.
const upstreamURL = "https://github.com/fernandojsg/hl7-dictionary"

// versions are the HL7 versions shipped, in ascending order.
var versions = []string{"2.3", "2.3.1", "2.4", "2.5", "2.5.1"}

// options are the parsed command-line flags.
type options struct {
	src           string
	out           string
	check         bool
	allowUnpinned bool
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "gendict:", err)
		os.Exit(1)
	}
}

// run parses args and performs the generation or check, writing progress to
// stdout. It returns an error for anything that should produce a non-zero
// exit, including drift in -check mode.
func run(args []string, stdout, stderr io.Writer) error {
	var opts options
	fs := flag.NewFlagSet("gendict", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.src, "src", "", "path to an hl7-dictionary checkout (required)")
	fs.StringVar(&opts.out, "out", "hl7/spec/data", "directory to write hl7-<version>.json and NOTICE.md into")
	fs.BoolVar(&opts.check, "check", false, "regenerate in memory and exit 1 if the files in -out differ")
	fs.BoolVar(&opts.allowUnpinned, "allow-unpinned", false, "skip verifying that -src is at the pinned commit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if opts.src == "" {
		return errors.New("-src is required: the path to an hl7-dictionary checkout")
	}
	if info, err := os.Stat(opts.src); err != nil {
		return fmt.Errorf("checkout %s: %w", opts.src, err)
	} else if !info.IsDir() {
		return fmt.Errorf("checkout %s is not a directory", opts.src)
	}
	if !opts.allowUnpinned {
		if err := checkPin(opts.src); err != nil {
			return err
		}
	}

	files, err := generate(opts.src)
	if err != nil {
		return err
	}
	if opts.check {
		return checkDrift(opts.out, files, stdout)
	}
	return writeFiles(opts.out, files, stdout)
}

// checkPin verifies the checkout's HEAD is the pinned commit.
func checkPin(src string) error {
	cmd := exec.Command("git", "-C", src, "rev-parse", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("checkout %s: cannot determine its commit (%v); use -allow-unpinned to skip the pin check", src, err)
	}
	head := strings.TrimSpace(string(out))
	if head != Commit {
		return fmt.Errorf("checkout %s is at %s, want pinned commit %s", src, head, Commit)
	}
	return nil
}

// generate converts the checkout into the set of files to emit, keyed by base
// name. Nothing is written.
func generate(src string) (map[string][]byte, error) {
	shared, err := tablesShared(src)
	if err != nil {
		return nil, err
	}
	var sharedTables map[string]spec.Table
	if shared {
		sharedTables, err = loadTables(filepath.Join(src, "lib", "tables.js"))
		if err != nil {
			return nil, err
		}
	}

	files := make(map[string][]byte, len(versions)+1)
	dangling := make(map[string]int, len(versions))
	for _, version := range versions {
		tables := sharedTables
		if !shared {
			tables, err = loadTables(filepath.Join(src, "lib", version, "tables.js"))
			if err != nil {
				return nil, err
			}
		}
		dict, err := convertVersion(src, version, tables)
		if err != nil {
			return nil, err
		}
		dangling[version] = countDanglingTables(dict)
		encoded, err := json.MarshalIndent(dict, "", "  ")
		if err != nil {
			return nil, err
		}
		files["hl7-"+version+".json"] = append(encoded, '\n')
	}
	files["NOTICE.md"] = []byte(notice(shared, dangling))
	return files, nil
}

// tablesShared reports whether the checkout has one shared lib/tables.js
// (true) or per-version lib/<ver>/tables.js files (false). It is an error to
// have neither for any shipped version.
func tablesShared(src string) (bool, error) {
	if _, err := os.Stat(filepath.Join(src, "lib", "tables.js")); err == nil {
		return true, nil
	}
	for _, version := range versions {
		path := filepath.Join(src, "lib", version, "tables.js")
		if _, err := os.Stat(path); err != nil {
			return false, fmt.Errorf("checkout %s has neither lib/tables.js nor %s", src, path)
		}
	}
	return false, nil
}

// upstreamField is one entry of a segment's fields or a data type's
// subfields as hl7-dictionary encodes it.
type upstreamField struct {
	Datatype string `json:"datatype"`
	Desc     string `json:"desc"`
	Opt      int    `json:"opt"`
	Rep      *int   `json:"rep"`
	Len      int    `json:"len"`
	Table    int    `json:"table"`
}

// upstreamSegment is one segment definition as hl7-dictionary encodes it.
type upstreamSegment struct {
	Desc   string          `json:"desc"`
	Fields []upstreamField `json:"fields"`
}

// upstreamDataType is one data type definition as hl7-dictionary encodes it.
type upstreamDataType struct {
	Desc      string          `json:"desc"`
	Subfields []upstreamField `json:"subfields"`
}

// convertVersion reads one version's segments.js and fields.js and builds
// its dictionary.
func convertVersion(src, version string, tables map[string]spec.Table) (*spec.Dictionary, error) {
	var segments map[string]upstreamSegment
	if err := loadJS(filepath.Join(src, "lib", version, "segments.js"), &segments); err != nil {
		return nil, err
	}
	var dataTypes map[string]upstreamDataType
	if err := loadJS(filepath.Join(src, "lib", version, "fields.js"), &dataTypes); err != nil {
		return nil, err
	}

	dict := &spec.Dictionary{
		Version:   version,
		Segments:  make(map[string]spec.Segment, len(segments)),
		DataTypes: make(map[string]spec.DataType, len(dataTypes)),
		Tables:    tables,
	}
	for id, seg := range segments {
		fields := make([]spec.Field, 0, len(seg.Fields))
		for i, f := range seg.Fields {
			field, err := convertField(f, fmt.Sprintf("%s segment %s field %d", version, id, i+1))
			if err != nil {
				return nil, err
			}
			fields = append(fields, field)
		}
		dict.Segments[id] = spec.Segment{Name: seg.Desc, Fields: fields}
	}
	for name, dt := range dataTypes {
		components := make([]spec.Component, 0, len(dt.Subfields))
		for i, c := range dt.Subfields {
			field, err := convertField(c, fmt.Sprintf("%s data type %s component %d", version, name, i+1))
			if err != nil {
				return nil, err
			}
			components = append(components, spec.Component{
				Name:        field.Name,
				DataType:    field.DataType,
				Length:      field.Length,
				Optionality: field.Optionality,
				Table:       field.Table,
			})
		}
		dict.DataTypes[name] = spec.DataType{Name: dt.Desc, Components: components}
	}
	return dict, nil
}

// convertField maps one upstream field or subfield. where names the element
// for error messages.
func convertField(f upstreamField, where string) (spec.Field, error) {
	opt, err := optionality(f.Opt)
	if err != nil {
		return spec.Field{}, fmt.Errorf("%s: %w", where, err)
	}
	table, err := tableID(f.Table)
	if err != nil {
		return spec.Field{}, fmt.Errorf("%s: %w", where, err)
	}
	if f.Len < 0 {
		return spec.Field{}, fmt.Errorf("%s: negative length %d", where, f.Len)
	}
	maxRepeats := 1
	if f.Rep != nil {
		if *f.Rep < 0 {
			return spec.Field{}, fmt.Errorf("%s: negative repetition %d", where, *f.Rep)
		}
		maxRepeats = *f.Rep
	}
	return spec.Field{
		Name:        f.Desc,
		DataType:    f.Datatype,
		Length:      f.Len,
		Optionality: opt,
		MaxRepeats:  maxRepeats,
		Table:       table,
	}, nil
}

// optionality maps hl7-dictionary's numeric usage code to the HL7 letter.
// The data files use 1, 2, and 3 for O, R, and C (the upstream README's
// legend is written 0, 1, 2 but the files are one higher: MSH-9 and MSH-12,
// both required, carry opt 2). Anything else is an error, never coerced.
func optionality(opt int) (spec.Optionality, error) {
	switch opt {
	case 1:
		return spec.Optional, nil
	case 2:
		return spec.Required, nil
	case 3:
		return spec.Conditional, nil
	}
	return "", fmt.Errorf("optionality code %d is not one of 1 (O), 2 (R), or 3 (C)", opt)
}

// tableID renders an upstream table number as a zero-padded four-digit ID,
// or empty for 0 (no table).
func tableID(table int) (string, error) {
	switch {
	case table == 0:
		return "", nil
	case table < 0 || table > 9999:
		return "", fmt.Errorf("table number %d is not in 1..9999", table)
	}
	return fmt.Sprintf("%04d", table), nil
}

// countDanglingTables counts the distinct table IDs referenced by fields and
// components that the dictionary does not define.
func countDanglingTables(dict *spec.Dictionary) int {
	missing := map[string]bool{}
	note := func(id string) {
		if id != "" {
			if _, ok := dict.Tables[id]; !ok {
				missing[id] = true
			}
		}
	}
	for _, seg := range dict.Segments {
		for _, f := range seg.Fields {
			note(f.Table)
		}
	}
	for _, dt := range dict.DataTypes {
		for _, c := range dt.Components {
			note(c.Table)
		}
	}
	return len(missing)
}

// loadJS reads a `var x = {...};` file and decodes its object into v.
func loadJS(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	body, err := extractBody(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// extractBody slices a JavaScript source file from its first `{` to its last
// `}` inclusive, which for hl7-dictionary's lib files is a JSON object.
func extractBody(src []byte) ([]byte, error) {
	start := bytes.IndexByte(src, '{')
	end := bytes.LastIndexByte(src, '}')
	if start < 0 || end < start {
		return nil, errors.New("no {...} object found")
	}
	return src[start : end+1], nil
}

// loadTables reads a tables.js file. Entry order inside each table is the
// file's order, which encoding/json's map decoding would lose, so the values
// objects are walked token by token.
func loadTables(path string) (map[string]spec.Table, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	body, err := extractBody(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	tables, err := decodeTables(body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return tables, nil
}

// decodeTables decodes the tables object, preserving each table's value
// order.
func decodeTables(body []byte) (map[string]spec.Table, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := expectDelim(dec, '{'); err != nil {
		return nil, err
	}
	tables := map[string]spec.Table{}
	for dec.More() {
		rawID, err := expectString(dec)
		if err != nil {
			return nil, err
		}
		number, err := strconv.Atoi(rawID)
		if err != nil {
			return nil, fmt.Errorf("table key %q is not a number", rawID)
		}
		id, err := tableID(number)
		if err != nil || id == "" {
			return nil, fmt.Errorf("table key %q is not a table number in 1..9999", rawID)
		}
		if _, dup := tables[id]; dup {
			return nil, fmt.Errorf("table %s is defined twice", id)
		}
		table, err := decodeTable(dec, id)
		if err != nil {
			return nil, fmt.Errorf("table %s: %w", id, err)
		}
		tables[id] = table
	}
	if err := expectDelim(dec, '}'); err != nil {
		return nil, err
	}
	return tables, nil
}

// decodeTable decodes one {"desc": ..., "values": {...}} object.
func decodeTable(dec *json.Decoder, id string) (spec.Table, error) {
	table := spec.Table{ID: id}
	if err := expectDelim(dec, '{'); err != nil {
		return table, err
	}
	for dec.More() {
		key, err := expectString(dec)
		if err != nil {
			return table, err
		}
		switch key {
		case "desc":
			if table.Name, err = expectString(dec); err != nil {
				return table, err
			}
		case "values":
			if table.Entries, err = decodeEntries(dec); err != nil {
				return table, err
			}
		default:
			return table, fmt.Errorf("unexpected key %q", key)
		}
	}
	return table, expectDelim(dec, '}')
}

// decodeEntries decodes a {"code": "description", ...} object in order.
func decodeEntries(dec *json.Decoder) ([]spec.TableEntry, error) {
	if err := expectDelim(dec, '{'); err != nil {
		return nil, err
	}
	entries := []spec.TableEntry{}
	for dec.More() {
		code, err := expectString(dec)
		if err != nil {
			return nil, err
		}
		description, err := expectString(dec)
		if err != nil {
			return nil, err
		}
		entries = append(entries, spec.TableEntry{Code: code, Description: description})
	}
	return entries, expectDelim(dec, '}')
}

// expectDelim consumes one token and requires it to be the given delimiter.
func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return fmt.Errorf("expected %q, found %v", want, tok)
	}
	return nil
}

// expectString consumes one token and requires it to be a string.
func expectString(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", err
	}
	s, ok := tok.(string)
	if !ok {
		return "", fmt.Errorf("expected a string, found %v", tok)
	}
	return s, nil
}

// notice renders data/NOTICE.md. shared reports whether every version
// carries the same table set; dangling counts, per version, the referenced
// table IDs the data does not define.
func notice(shared bool, dangling map[string]int) string {
	var b strings.Builder
	b.WriteString("# Dictionary Data Attribution\n\n")
	b.WriteString("The `hl7-*.json` files in this directory are generated by `tools/gendict`\n")
	b.WriteString("from the [hl7-dictionary](" + upstreamURL + ") project,\n")
	b.WriteString("pinned to commit `" + Commit + "`. Regenerate with:\n\n")
	b.WriteString("    go run ./tools/gendict -src /path/to/hl7-dictionary\n\n")
	b.WriteString("hl7-dictionary is © 2015 Fernando Serrano and licensed under the MIT License;\n")
	b.WriteString("the full license text is reproduced below as its terms require.\n\n")
	b.WriteString("HL7® and Health Level Seven® are registered trademarks of Health Level Seven\n")
	b.WriteString("International. The underlying HL7 v2 specification content has been made\n")
	b.WriteString("freely available by HL7 International. This project is not affiliated with,\n")
	b.WriteString("endorsed by, or certified by Health Level Seven International.\n\n")

	b.WriteString("## Provenance notes\n\n")
	if shared {
		b.WriteString("- Tables are shared across versions: the pinned commit ships a single\n")
		b.WriteString("  `lib/tables.js`, so every version file carries the same `tables` object.\n")
		b.WriteString("  They are not version-specific.\n")
	} else {
		b.WriteString("- Tables are version-specific: the pinned commit ships `lib/<version>/tables.js`\n")
		b.WriteString("  for each version, and each version file carries its own `tables` object.\n")
	}
	b.WriteString("- Optionality is mapped from upstream's numeric `opt` as 1 → `O`, 2 → `R`,\n")
	b.WriteString("  3 → `C`. Upstream's README describes the legend as 0/1/2, but its data\n")
	b.WriteString("  files are one higher (MSH-9 and MSH-12, both required, carry `opt: 2`);\n")
	b.WriteString("  the data is followed. Code 3 appears only on data type components in 2.5\n")
	b.WriteString("  and 2.5.1 (for example HD.2, EI.3, XCN.8), which the standard marks\n")
	b.WriteString("  conditional. Any other code makes generation fail rather than guess.\n")
	b.WriteString("- Repetition is upstream's `rep` verbatim as `maxRepeats`: 0 unbounded,\n")
	b.WriteString("  1 non-repeating, n at most n.\n")
	b.WriteString("- Some fields and components reference table numbers that upstream does\n")
	b.WriteString("  not define in its tables file. The references are kept, because the\n")
	b.WriteString("  number is still the correct HL7 table ID; `Dictionary.Table` simply\n")
	b.WriteString("  reports not-found for them. Distinct undefined references per version:")
	for _, version := range versions {
		fmt.Fprintf(&b, " %s: %d;", version, dangling[version])
	}
	b.WriteString("\n\n---\n\n")
	b.WriteString(mitLicense)
	return b.String()
}

// mitLicense is upstream's LICENSE.md text.
const mitLicense = `The MIT License (MIT)
Copyright (c) 2015 Fernando Serrano

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE
OR OTHER DEALINGS IN THE SOFTWARE.
`

// writeFiles writes every generated file into dir, creating it if needed.
func writeFiles(dir string, files map[string][]byte, stdout io.Writer) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range sortedNames(files) {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "wrote %s (%d bytes)\n", path, len(files[name]))
	}
	return nil
}

// checkDrift compares the generated files against those in dir and returns
// an error naming every file that is missing or differs.
func checkDrift(dir string, files map[string][]byte, stdout io.Writer) error {
	var drifted []string
	for _, name := range sortedNames(files) {
		path := filepath.Join(dir, name)
		existing, err := os.ReadFile(path)
		switch {
		case err != nil:
			drifted = append(drifted, path+" (missing)")
		case !bytes.Equal(existing, files[name]):
			drifted = append(drifted, path+" (differs)")
		default:
			_, _ = fmt.Fprintf(stdout, "ok %s\n", path)
		}
	}
	if len(drifted) > 0 {
		return fmt.Errorf("committed data differs from the pinned upstream: %s", strings.Join(drifted, ", "))
	}
	return nil
}

// sortedNames returns the map's keys in order, for deterministic output.
func sortedNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
