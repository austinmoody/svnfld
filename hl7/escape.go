package hl7

import (
	"bytes"
	"strings"
)

// Value returns the span's text with HL7 escape sequences decoded against the
// delimiters this message declared — `\F\` becomes whatever MSH-1 declared,
// not necessarily a pipe.
//
// Recognized sequences are `\F\`, `\S\`, `\T\`, `\R\`, `\E\`, and the hex
// form `\Xhh..\`. Anything else is left exactly as it appears in the source:
// decoding never discards content it does not understand. The encoded
// original stays available through [Message.Raw].
func (m *Message) Value(span Span) string {
	return m.Delimiters.Decode(m.Raw(span))
}

// Decode returns text with HL7 escape sequences resolved against these
// delimiters. When no escape character is declared there are no escape
// sequences to find, so decoding is the identity.
//
// Unrecognized bodies (`\H\`, `\Z99\`), unterminated escapes, empty escapes,
// and escapes naming a delimiter that was never declared are all left
// literal, escape characters included.
func (d Delimiters) Decode(raw []byte) string {
	if !d.Escape.Present {
		return string(raw)
	}
	escape := d.Escape.Byte
	if bytes.IndexByte(raw, escape) < 0 {
		return string(raw)
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); {
		if raw[i] != escape {
			out = append(out, raw[i])
			i++
			continue
		}
		// Find the closing escape character.
		j := i + 1
		for j < len(raw) && raw[j] != escape {
			j++
		}
		if j >= len(raw) || j == i+1 {
			// Unterminated or empty — keep the escape character literal and
			// carry on from the next byte, so `\\` stays `\\`.
			out = append(out, raw[i])
			i++
			continue
		}
		if decoded, ok := d.decodeEscapeBody(raw[i+1 : j]); ok {
			out = append(out, decoded...)
		} else {
			// Unknown sequence — keep the whole thing, delimiters included.
			out = append(out, raw[i:j+1]...)
		}
		i = j + 1
	}
	return string(out)
}

// decodeEscapeBody resolves the bytes between two escape characters. It
// reports false for anything it does not recognize, including an escape that
// names a delimiter this message never declared, so the caller can leave the
// sequence literal.
func (d Delimiters) decodeEscapeBody(body []byte) ([]byte, bool) {
	if len(body) == 1 {
		switch body[0] {
		case 'F':
			return []byte{d.Field}, true
		case 'S':
			return optionalBytes(d.Component)
		case 'T':
			return optionalBytes(d.Subcomponent)
		case 'R':
			return optionalBytes(d.Repetition)
		case 'E':
			return optionalBytes(d.Escape)
		}
		return nil, false
	}
	if len(body) >= 3 && body[0] == 'X' && (len(body)-1)%2 == 0 {
		decoded := make([]byte, 0, (len(body)-1)/2)
		for k := 1; k < len(body); k += 2 {
			high, highOK := hexValue(body[k])
			low, lowOK := hexValue(body[k+1])
			if !highOK || !lowOK {
				return nil, false
			}
			decoded = append(decoded, high<<4|low)
		}
		return decoded, true
	}
	return nil, false
}

// optionalBytes renders a declared delimiter as its byte, and reports false
// when the message never declared it.
func optionalBytes(b OptionalByte) ([]byte, bool) {
	if !b.Present {
		return nil, false
	}
	return []byte{b.Byte}, true
}

// hexValue converts one hexadecimal digit, in either case.
func hexValue(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	}
	return 0, false
}

// Encode is the inverse of [Delimiters.Decode]: it replaces literal delimiter
// characters with their escape sequences, so the result can be substituted
// into a message without changing its structure. The escape character itself
// is escaped first, so decoding the result recovers the original text.
//
// A message that declared no escape character has no way to express an escape
// sequence, so encoding is the identity there.
func (d Delimiters) Encode(text string) string {
	if !d.Escape.Present {
		return text
	}
	escape := string(d.Escape.Byte)
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); i++ {
		b := text[i]
		switch {
		case b == d.Escape.Byte:
			out.WriteString(escape + "E" + escape)
		case b == d.Field:
			out.WriteString(escape + "F" + escape)
		case d.Component.Present && b == d.Component.Byte:
			out.WriteString(escape + "S" + escape)
		case d.Subcomponent.Present && b == d.Subcomponent.Byte:
			out.WriteString(escape + "T" + escape)
		case d.Repetition.Present && b == d.Repetition.Byte:
			out.WriteString(escape + "R" + escape)
		default:
			out.WriteByte(b)
		}
	}
	return out.String()
}
