package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// cell is one rendered unit of the raw view: the text one source rune (or
// one invalid byte) became, its display width, and the source offset it
// began at.
type cell struct {
	text   string
	width  int
	offset int
}

// rawView is the message's source bytes rendered one segment per line, with
// enough bookkeeping to map any span back onto the cells it covers.
type rawView struct {
	lines [][]cell
	// lineStart is the source offset each line begins at; lineEnd the
	// offset of its terminator (or of the end of the source).
	lineStart, lineEnd []int
}

// buildRaw renders the source. CR, LF, and CRLF end a line and are not
// shown; every other byte is rendered through [termtext.Value], so control bytes
// and invalid UTF-8 take up visible cells without shifting anything else.
func buildRaw(src []byte) *rawView {
	v := &rawView{}
	var line []cell
	start := 0
	flush := func(end int) {
		v.lines = append(v.lines, line)
		v.lineStart = append(v.lineStart, start)
		v.lineEnd = append(v.lineEnd, end)
		line = nil
	}
	for i := 0; i < len(src); {
		b := src[i]
		if b == '\r' || b == '\n' {
			flush(i)
			if b == '\r' && i+1 < len(src) && src[i+1] == '\n' {
				i++
			}
			i++
			start = i
			continue
		}
		_, size := utf8.DecodeRune(src[i:])
		text := termtext.Value(src[i : i+size])
		line = append(line, cell{text: text, width: lipgloss.Width(text), offset: i})
		i += size
	}
	if len(line) > 0 || start < len(src) || len(v.lines) == 0 {
		flush(len(src))
	}
	return v
}

// lineRange is a highlighted run of cells on one line.
type lineRange struct {
	line       int
	start, end int // cell indices, half-open
}

// highlight maps a span onto the cells it covers, one range per line the
// span touches. An empty span, or one outside the source, highlights
// nothing.
func (v *rawView) highlight(span hl7.Span) []lineRange {
	if span.IsEmpty() {
		return nil
	}
	var out []lineRange
	for li, line := range v.lines {
		if v.lineEnd[li] <= span.Start || v.lineStart[li] >= span.End {
			continue
		}
		first, last := -1, -1
		for ci, c := range line {
			if c.offset >= span.Start && c.offset < span.End {
				if first < 0 {
					first = ci
				}
				last = ci
			}
		}
		if first >= 0 {
			out = append(out, lineRange{line: li, start: first, end: last + 1})
		}
	}
	return out
}

// render returns one string per line with the ranges styled. Lines are not
// truncated; the caller's viewport scrolls horizontally or clips.
func (v *rawView) render(ranges []lineRange, style lipgloss.Style) []string {
	byLine := make(map[int]lineRange, len(ranges))
	for _, r := range ranges {
		byLine[r.line] = r
	}
	out := make([]string, len(v.lines))
	for li, line := range v.lines {
		r, hl := byLine[li]
		var sb strings.Builder
		var run strings.Builder
		for ci, c := range line {
			if hl && ci == r.start {
				sb.WriteString(run.String())
				run.Reset()
			}
			run.WriteString(c.text)
			if hl && ci == r.end-1 {
				sb.WriteString(style.Render(run.String()))
				run.Reset()
			}
		}
		sb.WriteString(run.String())
		out[li] = sb.String()
	}
	return out
}

// plain returns the rendered lines with no styling.
func (v *rawView) plain() []string {
	return v.render(nil, lipgloss.NewStyle())
}

// firstLine is the line a highlight begins on, or 0 with none.
func firstLine(ranges []lineRange) int {
	if len(ranges) == 0 {
		return 0
	}
	return ranges[0].line
}
