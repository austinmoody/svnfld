package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/internal/termtext"
)

func TestBuildRawLines(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"cr", "MSH|a\rPID|b", []string{"MSH|a", "PID|b"}},
		{"crlf", "MSH|a\r\nPID|b\r\n", []string{"MSH|a", "PID|b"}},
		{"lf", "MSH|a\nPID|b", []string{"MSH|a", "PID|b"}},
		{"control byte", "MSH|a\x01b", []string{`MSH|a\x01b`}},
		{"empty", "", []string{""}},
		{"invalid utf8", "A\xffB", []string{`A\xffB`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buildRaw([]byte(tc.src)).plain()
			if !equalStrings(got, tc.want) {
				t.Errorf("lines %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRawOffsetMapOnFixtures(t *testing.T) {
	for _, name := range []string{"nonstandard_delims.hl7", "crlf_endings.hl7", "vxu_v04.hl7"} {
		src := readFile(t, corpusPath(name))
		msg := hl7.Parse(src)
		v := buildRaw(src)
		if len(v.lines) < len(msg.Segments) {
			t.Errorf("%s: %d raw lines for %d segments", name, len(v.lines), len(msg.Segments))
		}
		// Every leaf's span highlights exactly its own bytes, on one line.
		for _, leaf := range msg.Leaves() {
			if leaf.Span.IsEmpty() {
				continue
			}
			ranges := v.highlight(leaf.Span)
			if len(ranges) != 1 {
				t.Errorf("%s: %s spans %d lines", name, leaf.Path(), len(ranges))
				continue
			}
			r := ranges[0]
			var sb strings.Builder
			for _, c := range v.lines[r.line][r.start:r.end] {
				sb.WriteString(c.text)
			}
			if want := termtext.Value(msg.Raw(leaf.Span)); sb.String() != want {
				t.Errorf("%s: %s highlighted %q, want %q", name, leaf.Path(), sb.String(), want)
			}
		}
	}
}

func TestRawHighlightAfterEscapedByte(t *testing.T) {
	src := []byte("MSH|^~\\&|A\x01B|TARGET\rPID|1")
	msg := hl7.Parse(src)
	v := buildRaw(src)
	p, _ := hl7.ParsePath("MSH-4")
	m := msg.Resolve(p)
	ranges := v.highlight(m[0].Span)
	if len(ranges) != 1 || ranges[0].line != 0 {
		t.Fatalf("ranges %v", ranges)
	}
	lines := v.render(ranges, lipgloss.NewStyle().Reverse(true))
	if !strings.Contains(lines[0], "TARGET") {
		t.Errorf("rendered %q", lines[0])
	}
	var sb strings.Builder
	for _, c := range v.lines[0][ranges[0].start:ranges[0].end] {
		sb.WriteString(c.text)
	}
	if sb.String() != "TARGET" {
		t.Errorf("highlighted %q after an escaped byte", sb.String())
	}
}

func TestRawSegmentAndNothing(t *testing.T) {
	src := []byte("MSH|^~\\&|A\rOBX|1|ST|x\rOBX|2|ST|y")
	msg := hl7.Parse(src)
	v := buildRaw(src)
	seg := msg.Segments[2]
	ranges := v.highlight(seg.Span)
	if len(ranges) != 1 || ranges[0].line != 2 || ranges[0].start != 0 || ranges[0].end != len(v.lines[2]) {
		t.Errorf("segment ranges %v", ranges)
	}
	if v.highlight(hl7.Span{}) != nil {
		t.Error("zero span highlighted")
	}
	if v.highlight(hl7.Span{Start: 5, End: 5}) != nil {
		t.Error("empty span highlighted")
	}
	if v.highlight(hl7.Span{Start: 999, End: 1005}) != nil {
		t.Error("out-of-range span highlighted")
	}
}

func TestRawNoPanicOnEverything(t *testing.T) {
	var paths []string
	paths = append(paths, corpusFiles(t)...)
	paths = append(paths, mllpFiles(t)...)
	for _, path := range paths {
		src := readFile(t, path)
		for _, item := range hl7.Ingest(src) {
			v := buildRaw(item.Message.Source)
			for i := range item.Message.Segments {
				_ = v.render(v.highlight(item.Message.Segments[i].Span), lipgloss.NewStyle())
			}
			for _, leaf := range item.Message.Leaves() {
				_ = v.highlight(leaf.Span)
			}
		}
		_ = buildRaw(src).plain()
	}
}
