package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// visible renders bytes for display: valid printable UTF-8 passes through,
// and every control byte, invalid byte, or non-printable rune becomes an
// escape so nothing in a value can move the cursor or vanish. The segment
// separator is not special here; callers that split on it do so first.
func visible(b []byte) string {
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
