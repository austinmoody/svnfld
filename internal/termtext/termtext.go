// Package termtext renders message bytes as visible text for a terminal, so
// that nothing a message or a peer holds can move the cursor, clear the
// screen, change the window title, or write the clipboard. It uses the
// standard library only and is shared by the CLI and the viewer: one copy of
// the rule. Output that is not a terminal — a pipe or a file — is written
// unescaped by the callers, so piped bytes never change.
package termtext

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Value renders one value's bytes for display: valid printable UTF-8 passes
// through, and every control character (including CR and LF), DEL, C1
// control character, and invalid UTF-8 byte becomes a visible escape, so
// nothing in the value can control the terminal. The segment separator is not
// special here; callers that split on it do so first. A backslash is not
// escaped, so `\x1b` on screen can also be literal text in the value.
func Value(b []byte) string {
	var sb strings.Builder
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&sb, `\x%02x`, b[i])
		case r == '\t':
			sb.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&sb, `\x%02x`, r)
		case r >= 0x80 && r < 0xa0:
			fmt.Fprintf(&sb, `\u%04x`, r)
		default:
			sb.WriteRune(r)
		}
		i += size
	}
	return sb.String()
}

// Message renders a whole message for a terminal: it splits on CR, LF, and
// CRLF, escapes each line with [Value], and joins the lines with LF, so each
// segment takes one line. All trailing terminators are dropped — interior
// blank lines are kept — so the line feed the caller writes after the result
// does not leave an empty line after the message, however many terminators
// the message ends with.
func Message(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var lines []string
	start := 0
	for i := 0; i < len(b); {
		switch b[i] {
		case '\r', '\n':
			lines = append(lines, Value(b[start:i]))
			if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
				i++
			}
			i++
			start = i
		default:
			i++
		}
	}
	// A final run of terminators does not start empty last lines; the last
	// partial line, if any, always holds content.
	if start < len(b) {
		lines = append(lines, Value(b[start:]))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
