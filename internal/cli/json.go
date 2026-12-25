package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/austinmoody/svnfld/hl7"
)

// Key renders a leaf's position as its flat JSON key: the collapsed path in
// dot form — SEG, [N] when the segment recurs, .F, [R] when the field
// repeats, .C, .S. In the segment identifier every byte that is not an ASCII
// letter or digit is written as % followed by two uppercase hex digits, so
// that no two leaves of a message share a key: PID.5 yields PID%2E5.1. Keys
// are addresses of data, not echoes of a query; an encoded key is not a
// path — do not use it as one.
func Key(leaf hl7.Match) string {
	p := leaf.Path()
	var b strings.Builder
	writeEncodedSegment(&b, p.Segment)
	if p.SegmentOccurrence > 0 {
		b.WriteByte('[')
		b.WriteString(strconv.Itoa(p.SegmentOccurrence))
		b.WriteByte(']')
	}
	if p.Field == 0 {
		return b.String()
	}
	b.WriteByte('.')
	b.WriteString(strconv.Itoa(p.Field))
	if p.Repetition > 0 {
		b.WriteByte('[')
		b.WriteString(strconv.Itoa(p.Repetition))
		b.WriteByte(']')
	}
	if p.Component > 0 {
		b.WriteByte('.')
		b.WriteString(strconv.Itoa(p.Component))
	}
	if p.Subcomponent > 0 {
		b.WriteByte('.')
		b.WriteString(strconv.Itoa(p.Subcomponent))
	}
	return b.String()
}

// upperHex is the uppercase hexadecimal alphabet used to percent-encode bytes
// in a key's segment identifier.
const upperHex = "0123456789ABCDEF"

// writeEncodedSegment writes the segment identifier with every byte that is
// not an ASCII letter or digit as % followed by two uppercase hex digits.
// Encoding bytes, not characters, keeps invalid UTF-8 distinct (the JSON
// encoder would fold each such byte to U+FFFD), and encoding % itself means
// two different identifiers never render to the same text. After encoding,
// an identifier holds only letters, digits, and %, so the . or [ that
// follows it is never in doubt.
func writeEncodedSegment(b *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex[c>>4])
		b.WriteByte(upperHex[c&0x0f])
	}
}

// writeJSON emits the flat JSON form of each message and returns the number
// of leaves emitted across all messages. With a path, only leaves inside the
// path's matches are emitted. One message is a bare object; more are an
// array, or one object per line with ndjson. When terminal is set, DEL and C1
// control characters in values are written as JSON \u escapes (keys cannot hold
// them: the identifier is percent-encoded); in a pipe the object bytes are
// written exactly.
func writeJSON(w io.Writer, messages []*hl7.Message, path hl7.Path, scoped, raw, ndjson, terminal bool) int {
	total := 0
	objects := make([][]byte, len(messages))
	for i, m := range messages {
		obj, n := renderObject(m, path, scoped, raw)
		if terminal {
			obj = escapeJSONControl(obj)
		}
		objects[i] = obj
		total += n
	}
	switch {
	case ndjson:
		if len(messages) > 1 && total == 0 {
			return 0
		}
		for _, obj := range objects {
			_, _ = w.Write(obj)
			_, _ = io.WriteString(w, "\n")
		}
	case len(messages) == 1:
		_, _ = w.Write(objects[0])
		_, _ = io.WriteString(w, "\n")
	default:
		_, _ = io.WriteString(w, "[")
		if total > 0 {
			for i, obj := range objects {
				if i > 0 {
					_, _ = io.WriteString(w, ",")
				}
				_, _ = w.Write(obj)
			}
		}
		_, _ = io.WriteString(w, "]\n")
	}
	return total
}

// renderObject builds one message's object and returns how many elements
// matched: the resolver's matches when scoped by a path (an element can
// match yet hold no populated leaf), otherwise the leaves emitted.
func renderObject(m *hl7.Message, path hl7.Path, scoped, raw bool) ([]byte, int) {
	var scope []hl7.Match
	if scoped {
		scope = m.Resolve(path)
		if len(scope) == 0 {
			return []byte("{}"), 0
		}
	}
	var b []byte
	b = append(b, '{')
	n := 0
	for _, leaf := range m.Leaves() {
		if leaf.Span.Start == leaf.Span.End {
			continue
		}
		if scoped && !inScope(leaf, scope) {
			continue
		}
		if n > 0 {
			b = append(b, ',')
		}
		n++
		b = appendQuoted(b, Key(leaf))
		b = append(b, ':')
		if raw {
			b = appendQuoted(b, string(m.Raw(leaf.Span)))
		} else {
			b = appendQuoted(b, m.Value(leaf.Span))
		}
	}
	b = append(b, '}')
	if scoped {
		return b, len(scope)
	}
	return b, n
}

// inScope reports whether a leaf lies within one of the matches: same
// segment, span contained. Containment rather than position prefix, because
// a path may descend an unsplit level (PID-8.1 on an unsplit PID-8) and
// name the leaf with indexes the leaf itself does not carry.
func inScope(leaf hl7.Match, scope []hl7.Match) bool {
	for _, s := range scope {
		if s.Segment == leaf.Segment && leaf.Span.Start >= s.Span.Start && leaf.Span.End <= s.Span.End {
			return true
		}
	}
	return false
}

// appendQuoted appends s as a JSON string. Invalid UTF-8 becomes U+FFFD so
// the output is always valid JSON; HTML characters are left alone, since
// nothing here is HTML.
func appendQuoted(b []byte, s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return append(b, bytes.TrimRight(buf.Bytes(), "\n")...)
}

// escapeJSONControl rewrites DEL and C1 control characters in a JSON object
// as \u escapes, so a terminal cannot obey them. encoding/json already escapes
// C0 characters and replaces invalid UTF-8; DEL and C1 pass through, and they
// can appear only inside string literals, so a rune-wise walk of the object is
// exact. The result is still valid JSON and decodes to the same keys and
// values.
func escapeJSONControl(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		switch {
		case r == 0x7f:
			out = append(out, `\u007f`...)
		case r >= 0x80 && r < 0xa0:
			out = append(out, []byte(fmt.Sprintf(`\u%04x`, r))...)
		default:
			out = append(out, b[i:i+size]...)
		}
		i += size
	}
	return out
}
