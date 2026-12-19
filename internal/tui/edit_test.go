package tui

import (
	"bytes"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/austinmoody/svnfld/hl7"
)

// retype clears whatever the open input holds and types s a rune at a time,
// so the editor is driven exactly as a user drives it.
func retype(m Model, s string) (Model, tea.Cmd) {
	for range m.prompt.Value() {
		m, _ = press(m, "backspace")
	}
	if s == "" {
		return m, nil
	}
	return press(m, s)
}

// virtualPath returns the path of some virtual node in the open tree.
func virtualPath(t *testing.T, m Model) string {
	t.Helper()
	tr := m.doc().tree.tree
	for i := range tr.nodes {
		if tr.nodes[i].virtual {
			return tr.pathString(i)
		}
	}
	t.Fatal("no virtual node in the tree")
	return ""
}

func TestEnterOpensEditor(t *testing.T) {
	msg := parseInline(header + "PID|1||123||SMITH^JOHN^A|||F")

	t.Run("populated leaf", func(t *testing.T) {
		m := goTo(t, openModel(msg, "", ""), "PID-5.1")
		m, _ = press(m, "enter")
		if m.focus != focusEdit {
			t.Fatalf("focus %v, want focusEdit", m.focus)
		}
		if m.prompt.Value() != "SMITH" {
			t.Errorf("editor holds %q, want SMITH", m.prompt.Value())
		}
		if v := view(m); !strings.Contains(v, "Edit PID-5.1") || !strings.Contains(v, "enter confirm") || !strings.Contains(v, "esc cancel") {
			t.Errorf("editor view lacks title or footer hints:\n%s", v)
		}
	})

	t.Run("composite expands", func(t *testing.T) {
		m := goTo(t, openModel(msg, "", ""), "PID-5")
		m, _ = press(m, "enter")
		if m.focus == focusEdit {
			t.Error("enter on a composite opened the editor")
		}
		if !contains(paths(m.doc().tree), "PID-5.1") {
			t.Error("enter did not expand the composite")
		}
	})

	t.Run("delimiter fields are refused", func(t *testing.T) {
		for _, path := range []string{"MSH-1", "MSH-2"} {
			m := goTo(t, openModel(msg, "", ""), path)
			m, _ = press(m, "enter")
			if m.focus == focusEdit {
				t.Errorf("%s opened the editor", path)
			}
			if !strings.Contains(m.notice, "delimiters") {
				t.Errorf("%s notice = %q", path, m.notice)
			}
		}
	})

	t.Run("virtual node is refused", func(t *testing.T) {
		m, _ := press(openModel(msg, "", ""), "e") // show empty fields
		m = goTo(t, m, virtualPath(t, m))
		m, _ = press(m, "enter")
		if m.focus == focusEdit {
			t.Error("a virtual node opened the editor")
		}
		if !strings.Contains(m.notice, "structural editing") {
			t.Errorf("notice = %q", m.notice)
		}
	})

	t.Run("empty but present field", func(t *testing.T) {
		m, _ := press(openModel(msg, "", ""), "e")
		m = goTo(t, m, "PID-2")
		m, _ = press(m, "enter")
		if m.focus != focusEdit || m.prompt.Value() != "" {
			t.Fatalf("focus %v, editor %q; want the editor open and empty", m.focus, m.prompt.Value())
		}
		m, _ = retype(m, "NEW")
		m, _ = press(m, "enter")
		if got := valueAt(t, m.doc().msg, "PID-2"); got != "NEW" {
			t.Errorf("PID-2 = %q, want NEW", got)
		}
		if !strings.Contains(string(m.doc().msg.Source), "PID|1|NEW|123") {
			t.Errorf("source = %q", m.doc().msg.Source)
		}
	})
}

// valueAt resolves a path and returns its decoded value.
func valueAt(t *testing.T, msg *hl7.Message, path string) string {
	t.Helper()
	p, err := hl7.ParsePath(path)
	if err != nil {
		t.Fatal(err)
	}
	matches := msg.Resolve(p)
	if len(matches) == 0 {
		return ""
	}
	return msg.Value(matches[0].Span)
}

func TestEditConfirm(t *testing.T) {
	tests := []struct {
		name    string
		msg     *hl7.Message
		path    string
		value   string
		want    string // decoded value after the edit
		wantSeg string // substring the source must contain, when set
	}{
		{
			name: "plain value", msg: parseInline(header + "PID|1||123||SMITH^JOHN^A|||F"),
			path: "PID-5.1", value: "JONES", want: "JONES", wantSeg: "JONES^JOHN^A",
		},
		{
			name: "component separator is escaped", msg: parseInline(header + "PID|1||123||SMITH^JOHN^A|||F"),
			path: "PID-5.1", value: "A^B", want: "A^B", wantSeg: `A\S\B^JOHN^A`,
		},
		{
			name: "field separator is escaped", msg: parseInline(header + "PID|1||123||SMITH^JOHN^A|||F"),
			path: "PID-5.1", value: "A|B", want: "A|B", wantSeg: `A\F\B`,
		},
		{
			name: "no MSH", msg: hl7.Parse([]byte("PID|1||123")),
			path: "PID-3", value: "999", want: "999", wantSeg: "PID|1||999",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := goTo(t, openModel(tc.msg, "", ""), tc.path)
			m, _ = press(m, "enter")
			m, _ = retype(m, tc.value)
			m, _ = press(m, "enter")
			if m.focus != focusTree {
				t.Errorf("editor still open (focus %v, notice %q)", m.focus, m.notice)
			}
			if got := valueAt(t, m.doc().msg, tc.path); got != tc.want {
				t.Errorf("%s = %q, want %q", tc.path, got, tc.want)
			}
			if tc.wantSeg != "" && !strings.Contains(string(m.doc().msg.Source), tc.wantSeg) {
				t.Errorf("source %q lacks %q", m.doc().msg.Source, tc.wantSeg)
			}
			if selectedPath(m) != tc.path {
				t.Errorf("selection moved to %s, want %s", selectedPath(m), tc.path)
			}
			if !m.doc().dirty {
				t.Error("committed edit did not mark the document modified")
			}
			if !strings.Contains(view(m), "modified") {
				t.Error("status line lacks the modified marker")
			}
		})
	}
}

func TestEditPreservesStructureAndBytes(t *testing.T) {
	t.Run("component count is unchanged", func(t *testing.T) {
		m := goTo(t, openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", ""), "PID-5.1")
		before := componentCount(t, m.doc().msg)
		m, _ = press(m, "enter")
		m, _ = retype(m, "A^B^C")
		m, _ = press(m, "enter")
		if after := componentCount(t, m.doc().msg); after != before {
			t.Errorf("components %d → %d; escaping must preserve structure", before, after)
		}
	})

	t.Run("CRLF bytes outside the span survive", func(t *testing.T) {
		orig := readFile(t, corpusPath("crlf_endings.hl7"))
		m := goTo(t, openModel(firstMessage(t, orig), "crlf_endings.hl7", ""), "PID-5.1")
		span := m.doc().selectedSpan()
		m, _ = press(m, "enter")
		m, _ = retype(m, "REPLACED")
		m, _ = press(m, "enter")
		got := m.doc().msg.Source
		if !bytes.Equal(got[:span.Start], orig[:span.Start]) {
			t.Error("bytes before the edited span changed")
		}
		tailOrig, tailGot := orig[span.End:], got[len(got)-(len(orig)-span.End):]
		if !bytes.Equal(tailOrig, tailGot) {
			t.Error("bytes after the edited span changed")
		}
		if bytes.Count(got, []byte("\r\n")) != bytes.Count(orig, []byte("\r\n")) {
			t.Error("CRLF terminators were not preserved")
		}
	})

	t.Run("nonstandard delimiters use the message's own escape", func(t *testing.T) {
		msg := firstMessage(t, readFile(t, corpusPath("nonstandard_delims.hl7")))
		m := goTo(t, openModel(msg, "", ""), "PID-5.1")
		m, _ = press(m, "enter")
		m, _ = retype(m, "X*Y")
		m, _ = press(m, "enter")
		src := string(m.doc().msg.Source)
		if !strings.Contains(src, "X!S!Y") {
			t.Errorf("value not escaped with the message's own escape character: %q", src)
		}
		if got := valueAt(t, m.doc().msg, "PID-5.1"); got != "X*Y" {
			t.Errorf("PID-5.1 = %q, want X*Y", got)
		}
	})
}

func componentCount(t *testing.T, msg *hl7.Message) int {
	t.Helper()
	p, err := hl7.ParsePath("PID-5")
	if err != nil {
		t.Fatal(err)
	}
	matches := msg.Resolve(p)
	if len(matches) == 0 {
		t.Fatal("no PID-5")
	}
	seg := msg.Segments[matches[0].Segment-1]
	for i := range seg.Fields {
		if seg.Fields[i].Number == 5 {
			return len(seg.Fields[i].Repetitions[0].Components)
		}
	}
	t.Fatal("no PID-5 field")
	return 0
}

func TestEditRefusalsAndCancel(t *testing.T) {
	t.Run("unchanged confirm is a no-op", func(t *testing.T) {
		m := goTo(t, openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", ""), "PID-5.1")
		before := append([]byte(nil), m.doc().msg.Source...)
		m, _ = press(m, "enter", "enter")
		if m.focus != focusTree {
			t.Errorf("focus %v after an unchanged confirm", m.focus)
		}
		if !bytes.Equal(m.doc().msg.Source, before) {
			t.Error("an unchanged confirm changed the bytes")
		}
		if m.doc().dirty || strings.Contains(view(m), "modified") {
			t.Error("an unchanged confirm marked the document modified")
		}
	})

	t.Run("esc cancels", func(t *testing.T) {
		m := goTo(t, openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", ""), "PID-5.1")
		before := append([]byte(nil), m.doc().msg.Source...)
		m, _ = press(m, "enter")
		m, _ = retype(m, "DISCARDED")
		m, _ = press(m, "esc")
		if m.focus != focusTree {
			t.Errorf("focus %v after esc", m.focus)
		}
		if !bytes.Equal(m.doc().msg.Source, before) {
			t.Error("cancel changed the bytes")
		}
		if m.doc().dirty {
			t.Error("cancel marked the document modified")
		}
		if got := valueAt(t, m.doc().msg, "PID-5.1"); got != "SMITH" {
			t.Errorf("PID-5.1 = %q, want SMITH", got)
		}
	})

	t.Run("a segment terminator can never enter a value", func(t *testing.T) {
		// The single-line input drops carriage returns and line feeds, so a
		// terminator is refused a level earlier than the library's own
		// ErrEditUnencodable check: it never reaches the value at all.
		m := goTo(t, openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", ""), "PID-5.1")
		m, _ = press(m, "enter")
		m, _ = retype(m, "A")
		m.prompt.SetValue("A\r\nB")
		if strings.ContainsAny(m.prompt.Value(), "\r\n") {
			t.Fatalf("editor holds a terminator: %q", m.prompt.Value())
		}
		m, _ = press(m, "enter")
		if strings.ContainsAny(string(m.doc().msg.Source[:len(header)-1]), "\n") {
			t.Error("a terminator reached the message header")
		}
		if got := valueAt(t, m.doc().msg, "PID-5.1"); strings.ContainsAny(got, "\r\n") {
			t.Errorf("committed value holds a terminator: %q", got)
		}
		if n := len(m.doc().msg.Segments); n != 2 {
			t.Errorf("%d segments after the edit, want 2 — a terminator split the message", n)
		}
	})

	t.Run("unprotectable delimiter is refused", func(t *testing.T) {
		// MSH-2 declares no escape character, so a field separator in the
		// value could not be protected.
		msg := parseInline("MSH|^~|A|B|C|D|20240101||ADT^A01|1|P|2.5.1\nPID|1||123||SMITH")
		m := goTo(t, openModel(msg, "", ""), "PID-5")
		before := append([]byte(nil), m.doc().msg.Source...)
		m, _ = press(m, "enter")
		m, _ = retype(m, "A|B")
		m, _ = press(m, "enter")
		if m.focus != focusEdit {
			t.Errorf("focus %v; the editor must stay open on a refusal", m.focus)
		}
		if !bytes.Equal(m.doc().msg.Source, before) {
			t.Error("a refused edit changed the bytes")
		}
	})
}

func TestModifiedMarkerAndDiagnosticsAfterCommit(t *testing.T) {
	t.Run("marker survives view changes", func(t *testing.T) {
		m := goTo(t, openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", ""), "PID-5.1")
		m, _ = press(m, "enter")
		m, _ = retype(m, "JONES")
		m, _ = press(m, "enter")
		for _, key := range []string{"r", "r", "v"} {
			m, _ = press(m, key)
			if !strings.Contains(view(m), "modified") {
				t.Errorf("modified marker lost after %q", key)
			}
		}
	})

	t.Run("diagnostics follow the edit", func(t *testing.T) {
		m := openModel(parseInline(strings.Replace(header, "2.5.1", "2.9", 1)+"PID|1||123"), "", "")
		if len(m.doc().msg.Diagnostics) != 1 {
			t.Fatalf("%d diagnostics before the edit, want 1", len(m.doc().msg.Diagnostics))
		}
		m = goTo(t, m, "MSH-12")
		m, _ = press(m, "enter")
		m, _ = retype(m, "2.5.1")
		m, _ = press(m, "enter")
		if n := len(m.doc().msg.Diagnostics); n != 0 {
			t.Errorf("%d diagnostics after the edit, want 0: %v", n, m.doc().msg.Diagnostics)
		}
		if v := view(m); !strings.Contains(v, "0 diagnostics") || !strings.Contains(v, "2.5.1 (detected)") {
			t.Errorf("status line did not follow the edit:\n%s", strings.SplitN(v, "\n", 2)[0])
		}
	})
}

func TestEditorIgnoresNavigationAndStartsAtTheEnd(t *testing.T) {
	m := goTo(t, openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", ""), "PID-5.1")
	m, _ = press(m, "enter")
	if m.prompt.Position() != len("SMITH") {
		t.Errorf("cursor at %d, want the end (%d)", m.prompt.Position(), len("SMITH"))
	}
	for _, k := range []string{"down", "up", "j", "k", "pgdown", "home", "end"} {
		m, _ = press(m, k)
		if m.focus != focusEdit {
			t.Fatalf("%q left the editor", k)
		}
		if selectedPath(m) != "PID-5.1" {
			t.Errorf("%q moved the selection to %s while editing", k, selectedPath(m))
		}
	}
	// j and k are text in the editor, not navigation.
	if m.prompt.Value() != "SMITHjk" {
		t.Errorf("editor holds %q, want SMITHjk", m.prompt.Value())
	}
}
