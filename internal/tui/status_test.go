package tui

import (
	"strings"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
)

func TestStatusLine(t *testing.T) {
	vxu := parseFixture(t, "vxu_v04.hl7")
	got := statusLine(newDocument(vxu, "vxu_v04.hl7", ""), 1, 1)
	for _, want := range []string{"VXU^V04", "2.5.1 (detected)", "11 segments", "vxu_v04.hl7", "0 diagnostics"} {
		if !strings.Contains(got, want) {
			t.Errorf("status %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, " of ") {
		t.Errorf("single message shows a count: %q", got)
	}

	noType := parseInline("MSH|^~\\&|A|B|C|D|20240101|||1|P|2.5.1")
	if s := statusLine(newDocument(noType, "", ""), 1, 1); !strings.Contains(s, "—") || !strings.Contains(s, "stdin") {
		t.Errorf("missing MSH-9 / stdin: %q", s)
	}

	unknownVersion := parseInline(strings.Replace(header, "2.5.1", "2.9", 1))
	if s := statusLine(newDocument(unknownVersion, "", ""), 1, 1); !strings.Contains(s, "2.5.1 (fallback, declared 2.9)") || !strings.Contains(s, "1 diagnostic ") && !strings.HasSuffix(s, "1 diagnostic") {
		t.Errorf("fallback status %q", s)
	}
	if v := versionLabel(spec.DetectVersion(vxu), "2.3"); v != "2.3 (override, declared 2.5.1)" {
		t.Errorf("override label %q", v)
	}
	if v := versionLabel(spec.DetectVersion(hl7.Parse(nil)), "2.3"); v != "2.3 (override, none declared)" {
		t.Errorf("override on empty %q", v)
	}
	if v := versionLabel(spec.DetectVersion(hl7.Parse(nil)), ""); v != "2.5.1 (fallback, none declared)" {
		t.Errorf("fallback on empty %q", v)
	}

	batch := readFile(t, corpusPath("batch.hl7"))
	var msgs []*hl7.Message
	for _, item := range hl7.Ingest(batch) {
		if item.Kind == hl7.ItemMessage {
			msgs = append(msgs, item.Message)
		}
	}
	if s := statusLine(newDocument(msgs[0], "batch.hl7", ""), 1, len(msgs)); !strings.Contains(s, "1 of 5") {
		t.Errorf("batch status %q", s)
	}
	if mt := messageType(parseInline("MSH|^~\\&|A|B|C|D|20240101||ORU|1|P|2.5.1")); mt != "ORU" {
		t.Errorf("type without event %q", mt)
	}
}

func TestKeysAndHelp(t *testing.T) {
	help := helpText()
	for _, want := range []string{"/ ", "e ", "r ", "v ", "? ", "q ", "d ", "w ", "s ", "enter", "tab", "x ", "↑/k", "←/h"} {
		if !strings.Contains(help, want) {
			t.Errorf("help lacks %q:\n%s", want, help)
		}
	}
	footer := renderBindings(keys.footerBindings())
	for _, want := range []string{"/ filter", "w save", "s send", "q quit"} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer %q lacks %q", footer, want)
		}
	}
}
