package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// nodeByPath finds a node index by its rendered path.
func nodeByPath(t *testing.T, tr *tree, path string) int {
	t.Helper()
	for i := range tr.nodes {
		if tr.pathString(i) == path {
			return i
		}
	}
	t.Fatalf("no node %s", path)
	return -1
}

func lineMap(lines []detailLine) map[string]string {
	m := make(map[string]string)
	for _, l := range lines {
		m[l.label] = l.value
	}
	return m
}

func TestDetailLines(t *testing.T) {
	d := dict(t, "2.5.1")
	tests := []struct {
		name  string
		input string
		path  string
		want  map[string]string // label → exact value or substring (prefix "~")
		empty []string          // labels that must be absent
	}{
		{
			name: "PID-8 with table", input: header + "PID|1||123||SMITH^JOHN||19700101|F", path: "PID-8",
			want: map[string]string{
				"Segment": "PID — Patient Identification", "Field": "PID-8 Administrative Sex (IS)", "Type": "~IS — ",
				"Optionality": "O — Optional", "Repeats": "does not repeat", "Length": "1", "Table": "0001 Administrative Sex",
				"Decoded": "F", "Raw": "F", "Meaning": "Female",
			},
			empty: []string{"Components", "Component"},
		},
		{
			name: "PID-5.1 component", input: header + "PID|1||123||SMITH^JOHN", path: "PID-5.1",
			want: map[string]string{
				"Field": "PID-5 Patient Name (XPN)", "Component": "1 Family Name (FN)", "Type": "FN — Family Name",
				"Components": "~1 Surname ST", "Decoded": "SMITH", "Raw": "SMITH",
			},
		},
		{
			name: "PID-5 composite expansion", input: header + "PID|1||123||SMITH^JOHN", path: "PID-5",
			want: map[string]string{"Type": "XPN — Extended Person Name", "Components": "~2 Given Name ST", "Repeats": "unbounded"},
		},
		{
			name: "segment", input: header + "PID|1||123||SMITH^JOHN", path: "PID",
			want: map[string]string{"Segment": "PID — Patient Identification", "Fields present": "5", "Raw": "PID|1||123||SMITH^JOHN", "Occurrence": "1"},
		},
		{
			name: "unknown segment field", input: header + "ZPD|a|b|c", path: "ZPD-3",
			want: map[string]string{"Segment": "ZPD — unknown", "Field": "ZPD-3 unknown", "Type": unknown, "Optionality": unknown, "Repeats": unknown, "Length": unknown, "Table": unknown, "Decoded": "c"},
		},
		{
			name: "escape decoded and raw", input: header + `PID|1||123||SMITH \T\ SONS`, path: "PID-5",
			want: map[string]string{"Decoded": "SMITH & SONS", "Raw": `SMITH \T\ SONS`},
		},
		{
			name: "control byte visible", input: header + "PID|1||A\x01B", path: "PID-3",
			want: map[string]string{"Raw": `A\x01B`, "Decoded": `A\x01B`},
		},
		{
			name: "primitive has no expansion", input: header + "PID|1", path: "PID-1",
			want:  map[string]string{"Type": "SI — Sequence ID"},
			empty: []string{"Components"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := buildTree(parseInline(tc.input), d, false)
			got := lineMap(detailLines(tr, d, nodeByPath(t, tr, tc.path)))
			for label, want := range tc.want {
				v, ok := got[label]
				if !ok {
					t.Errorf("missing line %q (have %v)", label, got)
					continue
				}
				if strings.HasPrefix(want, "~") {
					if !strings.Contains(v, want[1:]) {
						t.Errorf("%s = %q, want containing %q", label, v, want[1:])
					}
				} else if v != want {
					t.Errorf("%s = %q, want %q", label, v, want)
				}
			}
			for _, label := range tc.empty {
				if _, ok := got[label]; ok {
					t.Errorf("unexpected line %q = %q", label, got[label])
				}
			}
		})
	}
}

func TestDetailVirtualAndEmpty(t *testing.T) {
	d := dict(t, "2.5.1")
	tr := buildTree(parseInline(header+"PID|1||123"), d, true)
	got := lineMap(detailLines(tr, d, nodeByPath(t, tr, "PID-8")))
	if got["Value"] != "not present in this message" || got["Table"] != "0001 Administrative Sex" {
		t.Errorf("virtual PID-8 lines %v", got)
	}
	if _, ok := got["Raw"]; ok {
		t.Errorf("virtual node has a raw line")
	}
	if lines := detailLines(tr, d, -1); lines != nil {
		t.Errorf("no selection produced lines %v", lines)
	}
	if lines := detailLines(buildTree(hl7.Parse(nil), d, false), d, 0); lines != nil {
		t.Errorf("empty tree produced lines %v", lines)
	}
}

func TestDetailDiagnosticOnElement(t *testing.T) {
	msg := parseInline(strings.Replace(header, "2.5.1", "2.9", 1))
	spec.DetectVersion(msg)
	d := dict(t, "2.5.1")
	tr := buildTree(msg, d, false)
	got := lineMap(detailLines(tr, d, nodeByPath(t, tr, "MSH-12")))
	if !strings.HasPrefix(got["Diagnostic"], string(hl7.DiagnosticUnknownVersion)) {
		t.Errorf("MSH-12 diagnostic line %q", got["Diagnostic"])
	}
	other := lineMap(detailLines(tr, d, nodeByPath(t, tr, "MSH-9")))
	if _, ok := other["Diagnostic"]; ok {
		t.Errorf("MSH-9 shows a diagnostic it does not own")
	}
}

func TestVisible(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "plain"},
		{"a\rb", `a\x0db`},
		{"tab\t", `tab\t`},
		{"\xff", `\xff`},
		{"é", "é"},
		{"\x7f", `\x7f`},
	}
	for _, tc := range tests {
		if got := termtext.Value([]byte(tc.in)); got != tc.want {
			t.Errorf("termtext.Value(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestDetailLabelsAreSeparatedFromValues guards the label column: it follows
// the longest label, so no value is ever rendered flush against its label.
func TestDetailLabelsAreSeparatedFromValues(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "vxu_v04.hl7", "")
	// A segment node has the longest labels ("Fields defined", "Fields
	// present"), which exactly filled the old fixed 14-column pad.
	m = goTo(t, m, "MSH")
	pane := ansi.Strip(m.detailPane())
	for _, label := range []string{"Fields defined", "Fields present", "Occurrence", "Segment", "Span"} {
		i := strings.Index(pane, label)
		if i < 0 {
			t.Errorf("detail pane lacks %q:\n%s", label, pane)
			continue
		}
		if rest := pane[i+len(label):]; !strings.HasPrefix(rest, " ") {
			t.Errorf("%q is not separated from its value: %q", label, firstLineOf(rest))
		}
	}
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
