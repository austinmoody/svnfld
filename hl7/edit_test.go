package hl7

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// spanOf parses a message literal and resolves path to exactly one span,
// so table rows can name their target as "PID-5.1".
func spanOf(t testing.TB, m *Message, path string) Span {
	t.Helper()
	p, err := ParsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	matches := m.Resolve(p)
	if len(matches) != 1 {
		t.Fatalf("Resolve(%q) returned %d matches, want exactly one", path, len(matches))
	}
	return matches[0].Span
}

const editSample = "MSH|^~\\&|APP|FAC|||20240101||ADT^A01|1|P|2.5.1\rPID|1||42^^^MR||DOE^JOHN^Q||19700101|M\rNK1|1|DOE^JANE\r"

func TestApply(t *testing.T) {
	m := Parse([]byte(editSample))
	pid5 := spanOf(t, m, "PID-5.2") // JOHN
	pid2 := spanOf(t, m, "PID-2")   // empty field between || after PID-1
	nk1 := m.Segments[2].Span       // NK1 line, without its terminator
	nk1Line := Span{nk1.Start, nk1.End + 1}
	cases := []struct {
		Name  string
		Edits []Edit
		Want  string
	}{
		{"none", nil,
			editSample},
		{"replace a leaf", []Edit{{pid5, []byte("JANE")}},
			strings.Replace(editSample, "DOE^JOHN^Q", "DOE^JANE^Q", 1)},
		{"insert into empty field", []Edit{{pid2, []byte("X")}},
			strings.Replace(editSample, "PID|1||42", "PID|1|X|42", 1)},
		{"delete a segment", []Edit{{nk1Line, nil}},
			strings.Replace(editSample, "NK1|1|DOE^JANE\r", "", 1)},
		{"out of order", []Edit{{nk1Line, nil}, {pid5, []byte("JANE")}},
			strings.Replace(strings.Replace(editSample, "DOE^JOHN^Q", "DOE^JANE^Q", 1), "NK1|1|DOE^JANE\r", "", 1)},
		{"adjacent", []Edit{{Span{pid5.Start, pid5.Start + 2}, []byte("ab")}, {Span{pid5.Start + 2, pid5.End}, []byte("cd")}},
			strings.Replace(editSample, "DOE^JOHN^Q", "DOE^abcd^Q", 1)},
		{"insertion adjacent to replacement", []Edit{{Span{pid5.End, pid5.End}, []byte(">")}, {pid5, []byte("JANE")}},
			strings.Replace(editSample, "DOE^JOHN^Q", "DOE^JANE>^Q", 1)},
		{"across a separator", []Edit{{Span{pid5.End - 1, pid5.End + 2}, []byte("!")}},
			strings.Replace(editSample, "DOE^JOHN^Q", "DOE^JOH!", 1)},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := m.Apply(tc.Edits...)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.Want {
				t.Errorf("Apply =\n%q\nwant\n%q", got, tc.Want)
			}
			if string(m.Source) != editSample {
				t.Error("Apply modified the receiver's source")
			}
		})
	}
}

func TestApplyPathological(t *testing.T) {
	cases := []struct {
		Name   string
		Source []byte
		Edit   Edit
		Want   string
	}{
		{"insert into empty message", nil, Edit{Span{0, 0}, []byte("MSH|")}, "MSH|"},
		{"splice inside binary garbage", binaryGarbage, Edit{Span{2, 5}, []byte("\r\n")}, "\x00\xff\r\nalf a segment\r\x80\x81"},
		{"insert into headerless content", []byte("|||||"), Edit{Span{0, 0}, []byte("MSH")}, "MSH|||||"},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := Parse(tc.Source).Apply(tc.Edit)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.Want {
				t.Errorf("Apply = %q, want %q", got, tc.Want)
			}
			checkSplice(t, tc.Source, tc.Edit.Span, tc.Edit.Replacement, got)
		})
	}
}

func TestApplyRejects(t *testing.T) {
	m := Parse([]byte(editSample))
	n := len(m.Source)
	cases := []struct {
		Name  string
		Edits []Edit
		Want  error
		Index string
	}{
		{"end past source", []Edit{{Span{0, n + 1}, nil}}, ErrEditOutOfRange, "edit 0"},
		{"negative start", []Edit{{Span{-1, 0}, nil}}, ErrEditOutOfRange, "edit 0"},
		{"inverted", []Edit{{Span{5, 4}, nil}}, ErrEditOutOfRange, "edit 0"},
		{"second is bad", []Edit{{Span{0, 1}, nil}, {Span{n, n + 1}, nil}}, ErrEditOutOfRange, "edit 1"},
		{"overlap", []Edit{{Span{0, 5}, nil}, {Span{4, 8}, nil}}, ErrEditConflict, "edit 1"},
		{"contained", []Edit{{Span{0, 10}, nil}, {Span{2, 3}, nil}}, ErrEditConflict, "edit 1"},
		{"insertion inside replacement", []Edit{{Span{1, 10}, nil}, {Span{4, 4}, []byte("b")}}, ErrEditConflict, "edit 1"},
		{"two insertions", []Edit{{Span{4, 4}, []byte("a")}, {Span{4, 4}, []byte("b")}}, ErrEditConflict, "edit 1"},
		{"insertion at start of replacement", []Edit{{Span{4, 8}, nil}, {Span{4, 4}, []byte("b")}}, ErrEditConflict, "edit 0"},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := m.Apply(tc.Edits...)
			if got != nil {
				t.Errorf("Apply returned output %q alongside an error", got)
			}
			if !errors.Is(err, tc.Want) {
				t.Fatalf("error = %v, want %v", err, tc.Want)
			}
			if !strings.Contains(err.Error(), tc.Index) {
				t.Errorf("error %q does not name %s", err, tc.Index)
			}
			if _, err := m.Commit(tc.Edits...); !errors.Is(err, tc.Want) {
				t.Errorf("Commit error = %v, want %v", err, tc.Want)
			}
		})
	}
}

func TestApplyDoesNotAlias(t *testing.T) {
	m := Parse([]byte(editSample))
	got, err := m.Apply()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, m.Source) {
		t.Fatalf("zero-edit Apply = %q, want the source", got)
	}
	got[0] = '#'
	if m.Source[0] != 'M' {
		t.Error("modifying Apply's output changed the source")
	}
}

// leafValues maps every leaf's rendered path to its decoded value.
func leafValues(m *Message) map[string]string {
	out := map[string]string{}
	for _, leaf := range m.Leaves() {
		out[leaf.Path().String()] = m.Value(leaf.Span)
	}
	return out
}

func TestCommitVXU(t *testing.T) {
	src := corpusFixture(t, "vxu_v04.hl7")
	m := Parse(src)
	before := leafValues(m)
	target := "PID-5.1"
	edit, err := m.SetValue(spanOf(t, m, target), "JONES")
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := len(m.Diagnostics)
	segments := len(m.Segments)

	got, err := m.Commit(edit)
	if err != nil {
		t.Fatal(err)
	}
	if v := got.Value(spanOf(t, got, target)); v != "JONES" {
		t.Errorf("%s after commit = %q, want JONES", target, v)
	}
	after := leafValues(got)
	if len(after) != len(before) {
		t.Errorf("leaf count changed from %d to %d", len(before), len(after))
	}
	for path, want := range before {
		if path == target {
			continue
		}
		if after[path] != want {
			t.Errorf("%s changed from %q to %q", path, want, after[path])
		}
	}
	if !bytes.Equal(m.Source, src) || len(m.Segments) != segments || len(m.Diagnostics) != diagnostics || m.Value(spanOf(t, m, target)) == "JONES" {
		t.Error("Commit modified the receiver")
	}
	if reapplied, _ := got.Apply(); !bytes.Equal(reapplied, got.Source) {
		t.Error("committed message does not round-trip")
	}
}

func TestCommitReparses(t *testing.T) {
	t.Run("deleting MSH adds the missing-header diagnostic", func(t *testing.T) {
		m := Parse([]byte(editSample))
		if hasDiagnostic(m, DiagnosticMissingHeaderSegment) {
			t.Fatal("sample already lacks a header")
		}
		msh := m.Segments[0].Span
		got, err := m.Commit(Edit{Span{msh.Start, msh.End + 1}, nil})
		if err != nil {
			t.Fatal(err)
		}
		if !hasDiagnostic(got, DiagnosticMissingHeaderSegment) {
			t.Errorf("diagnostics after deleting MSH = %v, want missing header", got.Diagnostics)
		}
	})
	t.Run("inserting MSH removes it", func(t *testing.T) {
		m := Parse([]byte("PID|1||42\r"))
		if !hasDiagnostic(m, DiagnosticMissingHeaderSegment) {
			t.Fatal("headerless input reported no missing header")
		}
		got, err := m.Commit(Edit{Span{0, 0}, []byte("MSH|^~\\&|A|B|||20240101||ADT^A01|1|P|2.5.1\r")})
		if err != nil {
			t.Fatal(err)
		}
		if hasDiagnostic(got, DiagnosticMissingHeaderSegment) {
			t.Errorf("diagnostics after inserting MSH = %v, want no missing header", got.Diagnostics)
		}
	})
	t.Run("rewriting MSH-2 changes the delimiters", func(t *testing.T) {
		m := Parse([]byte(editSample))
		if m.Value(spanOf(t, m, "PID-5.1")) != "DOE" {
			t.Fatal("sample PID-5.1 is not DOE")
		}
		got, err := m.Commit(Edit{spanOf(t, m, "MSH-2"), []byte("*~\\&")})
		if err != nil {
			t.Fatal(err)
		}
		if got.Delimiters.Component != Declared('*') {
			t.Errorf("component separator = %+v, want *", got.Delimiters.Component)
		}
		if v := got.Value(spanOf(t, got, "PID-5.1")); v != "DOE^JOHN^Q" {
			t.Errorf("PID-5.1 with * as component separator = %q, want the whole DOE^JOHN^Q", v)
		}
		got2, err := got.Commit(Edit{spanOf(t, got, "PID-5"), []byte("DOE*JOHN")})
		if err != nil {
			t.Fatal(err)
		}
		if v := got2.Value(spanOf(t, got2, "PID-5.2")); v != "JOHN" {
			t.Errorf("PID-5.2 split on * = %q, want JOHN", v)
		}
	})
}

func TestSetValueEncodes(t *testing.T) {
	cases := []struct {
		Name        string
		Source      string
		Path        string
		Text        string
		Replacement string
		Components  int
	}{
		{"plain", editSample, "PID-5.2", "JANE", "JANE", 3},
		{"component separator", editSample, "PID-5.2", "A^B", "A\\S\\B", 3},
		{"escape character", editSample, "PID-5.2", "A\\B", "A\\E\\B", 3},
		{"field and repetition", editSample, "PID-5.2", "A|B~C", "A\\F\\B\\R\\C", 3},
		{"nonstandard delimiter", string(corpusFixture(t, "nonstandard_delims.hl7")), "PID-5.2", "A*B^C~D", "A!S!B^C~D", 7},
		{"nonstandard escape", string(corpusFixture(t, "nonstandard_delims.hl7")), "PID-5.2", "A!B\\C%D", "A!E!B\\C!T!D", 7},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			m := Parse([]byte(tc.Source))
			span := spanOf(t, m, tc.Path)
			edit, err := m.SetValue(span, tc.Text)
			if err != nil {
				t.Fatal(err)
			}
			if edit.Span != span || string(edit.Replacement) != tc.Replacement {
				t.Errorf("SetValue = %+v %q, want span %+v %q", edit.Span, edit.Replacement, span, tc.Replacement)
			}
			got, err := m.Commit(edit)
			if err != nil {
				t.Fatal(err)
			}
			if v := got.Value(spanOf(t, got, tc.Path)); v != tc.Text {
				t.Errorf("decoded value after commit = %q, want %q", v, tc.Text)
			}
			pid := got.Segment("PID").Field(5)
			if n := len(pid.Repetitions[0].Components); n != tc.Components {
				t.Errorf("PID-5 has %d components after commit, want %d", n, tc.Components)
			}
		})
	}
}

func TestSetValueRejects(t *testing.T) {
	std := Parse([]byte(editSample))
	batch := Parse(corpusFixture(t, "batch.hl7"))
	noEscape := Parse([]byte("MSH|^~|A|B|||20240101||ADT^A01|1|P|2.5.1\rPID|1||42||DOE^JOHN\r"))
	if noEscape.Delimiters.Escape.Present {
		t.Fatal("two-character MSH-2 still declared an escape character")
	}
	msh2 := spanOf(t, std, "MSH-2")
	cases := []struct {
		Name string
		M    *Message
		Span Span
		Text string
		Want error
	}{
		{"MSH-1", std, spanOf(t, std, "MSH-1"), "#", ErrEditDelimiterField},
		{"MSH-2", std, msh2, "#", ErrEditDelimiterField},
		{"inside MSH-2", std, Span{msh2.Start + 1, msh2.Start + 1}, "#", ErrEditDelimiterField},
		{"end of MSH-2", std, Span{msh2.End, msh2.End}, "#", ErrEditDelimiterField},
		{"FHS-2", batch, spanOf(t, batch, "FHS-2"), "#", ErrEditDelimiterField},
		{"BHS-2", batch, spanOf(t, batch, "BHS-2"), "#", ErrEditDelimiterField},
		{"CR", std, spanOf(t, std, "PID-5.2"), "a\rb", ErrEditUnencodable},
		{"LF", std, spanOf(t, std, "PID-5.2"), "a\nb", ErrEditUnencodable},
		{"CRLF", std, spanOf(t, std, "PID-5.2"), "a\r\nb", ErrEditUnencodable},
		{"no escape, field separator", noEscape, spanOf(t, noEscape, "PID-5.2"), "a|b", ErrEditUnencodable},
		{"no escape, component separator", noEscape, spanOf(t, noEscape, "PID-5.2"), "a^b", ErrEditUnencodable},
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			edit, err := tc.M.SetValue(tc.Span, tc.Text)
			if !errors.Is(err, tc.Want) {
				t.Fatalf("error = %v, want %v", err, tc.Want)
			}
			if edit.Span != (Span{}) || edit.Replacement != nil {
				t.Errorf("SetValue returned %+v alongside an error, want the zero Edit", edit)
			}
		})
	}
	t.Run("no escape, plain text", func(t *testing.T) {
		edit, err := noEscape.SetValue(spanOf(t, noEscape, "PID-5.2"), "JANE")
		if err != nil || string(edit.Replacement) != "JANE" {
			t.Errorf("SetValue = %+v, %v; want JANE and no error", edit, err)
		}
	})
	t.Run("MSH-3 next to MSH-2 is allowed", func(t *testing.T) {
		if _, err := std.SetValue(spanOf(t, std, "MSH-3"), "NEWAPP"); err != nil {
			t.Error(err)
		}
	})
}

func FuzzApply(f *testing.F) {
	f.Add([]byte(editSample), 3, 8, []byte("x"))
	f.Add([]byte(editSample), 0, 0, []byte(""))
	f.Add([]byte{}, 0, 0, []byte("MSH|"))
	f.Add(binaryGarbage, 2, 5, []byte("\r\n"))
	f.Fuzz(func(t *testing.T, source []byte, start, end int, replacement []byte) {
		m := Parse(source)
		span := Span{start, end}
		got, err := m.Apply(Edit{span, replacement})
		if err != nil {
			if got != nil {
				t.Fatal("output alongside error")
			}
			return
		}
		if start < 0 || end > len(source) || end < start {
			t.Fatalf("accepted out-of-range span %+v", span)
		}
		checkSplice(t, source, span, replacement, got)
	})
}

func FuzzSetValue(f *testing.F) {
	src := corpusFixture(f, "vxu_v04.hl7")
	for _, seed := range []string{"JONES", "A^B", "a|b~c\\d&e", "", "\\X0D\\"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		m := Parse(src)
		components := len(m.Segment("PID").Field(5).Repetitions[0].Components)
		edit, err := m.SetValue(spanOf(t, m, "PID-5.1"), text)
		if err != nil {
			return
		}
		got, err := m.Commit(edit)
		if err != nil {
			t.Fatal(err)
		}
		if v := got.Value(spanOf(t, got, "PID-5.1")); v != text {
			t.Fatalf("value after commit = %q, want %q", v, text)
		}
		if n := len(got.Segment("PID").Field(5).Repetitions[0].Components); n != components {
			t.Fatalf("PID-5 component count changed from %d to %d", components, n)
		}
	})
}

// checkSplice asserts the single-edit splice property: prefix and suffix
// preserved, length changed by exactly the difference.
func checkSplice(t testing.TB, source []byte, span Span, replacement, got []byte) {
	t.Helper()
	if want := len(source) + len(replacement) - span.Len(); len(got) != want {
		t.Fatalf("output length %d, want %d", len(got), want)
	}
	if !bytes.Equal(got[:span.Start], source[:span.Start]) {
		t.Fatalf("prefix before %d changed", span.Start)
	}
	if !bytes.Equal(got[span.Start:span.Start+len(replacement)], replacement) {
		t.Fatalf("replacement not found at %d", span.Start)
	}
	if !bytes.Equal(got[span.Start+len(replacement):], source[span.End:]) {
		t.Fatalf("suffix after %d changed", span.End)
	}
}
