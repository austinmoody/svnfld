package hl7

import (
	"strings"
	"testing"
)

// nonstandardDelimiters is the `#*+!%` set from nonstandard_delims.hl7.
func nonstandardDelimiters() Delimiters {
	return Delimiters{
		Field:        '#',
		Component:    Declared('*'),
		Repetition:   Declared('+'),
		Escape:       Declared('!'),
		Subcomponent: Declared('%'),
	}
}

func TestDecodeStandardEscapes(t *testing.T) {
	tests := []struct {
		name       string
		delimiters Delimiters
		raw        string
		want       string
	}{
		{"field under conventional set", StandardDelimiters(), `a\F\b`, "a|b"},
		{"component under conventional set", StandardDelimiters(), `a\S\b`, "a^b"},
		{"subcomponent under conventional set", StandardDelimiters(), `a\T\b`, "a&b"},
		{"repetition under conventional set", StandardDelimiters(), `a\R\b`, "a~b"},
		{"escape under conventional set", StandardDelimiters(), `a\E\b`, `a\b`},
		{"several in one value", StandardDelimiters(), `\F\\S\\T\\R\\E\`, `|^&~\`},
		{"field under nonstandard set", nonstandardDelimiters(), `a!F!b`, "a#b"},
		{"component under nonstandard set", nonstandardDelimiters(), `a!S!b`, "a*b"},
		{"subcomponent under nonstandard set", nonstandardDelimiters(), `a!T!b`, "a%b"},
		{"repetition under nonstandard set", nonstandardDelimiters(), `a!R!b`, "a+b"},
		{"escape under nonstandard set", nonstandardDelimiters(), `a!E!b`, "a!b"},
		{"conventional sequences are literal under the nonstandard set", nonstandardDelimiters(), `a\S\b`, `a\S\b`},
		{"no escape character declared", Delimiters{Field: '|', Component: Declared('^')}, `a\S\b`, `a\S\b`},
		{"nothing to decode", StandardDelimiters(), "plain text", "plain text"},
		{"empty", StandardDelimiters(), "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.delimiters.Decode([]byte(tc.raw)); got != tc.want {
				t.Errorf("Decode(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestDecodeHexEscapes(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"single byte", `a\X0D\b`, "a\rb"},
		{"multiple bytes", `a\X0D0A\b`, "a\r\nb"},
		{"lowercase digits", `\X0d0a\`, "\r\n"},
		{"mixed case digits", `\XaF\`, "\xaf"},
		{"printable byte", `\X41\`, "A"},
		{"odd digit count is literal", `a\X0D0\b`, `a\X0D0\b`},
		{"single digit is literal", `\X0\`, `\X0\`},
		{"non-hex digits are literal", `\XZZ\`, `\XZZ\`},
		{"partially hex is literal", `\X0G\`, `\X0G\`},
		{"empty hex body is literal", `\X\`, `\X\`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StandardDelimiters().Decode([]byte(tc.raw)); got != tc.want {
				t.Errorf("Decode(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestDecodeLeavesUnrecognizedEscapesLiteral(t *testing.T) {
	undeclaredSubcomponent := Delimiters{
		Field:      '|',
		Component:  Declared('^'),
		Repetition: Declared('~'),
		Escape:     Declared('\\'),
	}
	tests := []struct {
		name       string
		delimiters Delimiters
		raw        string
		want       string
	}{
		{"highlight escape", StandardDelimiters(), `a\H\b`, `a\H\b`},
		{"normal escape", StandardDelimiters(), `a\N\b`, `a\N\b`},
		{"locally defined escape", StandardDelimiters(), `a\Z99\b`, `a\Z99\b`},
		{"unterminated escape at the end", StandardDelimiters(), `abc\`, `abc\`},
		{"unterminated escape with a body", StandardDelimiters(), `abc\F`, `abc\F`},
		{"adjacent escape characters", StandardDelimiters(), `a\\b`, `a\\b`},
		{"escape characters alone", StandardDelimiters(), `\\`, `\\`},
		{"undeclared delimiter named", undeclaredSubcomponent, `a\T\b`, `a\T\b`},
		{"undeclared delimiter alongside a declared one", undeclaredSubcomponent, `\S\\T\`, `^\T\`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.delimiters.Decode([]byte(tc.raw)); got != tc.want {
				t.Errorf("Decode(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestMessageValueDecodesAgainstItsOwnDelimiters(t *testing.T) {
	conventional := Parse([]byte(`MSH|^~\&|APP|FAC` + "\r" + `ZZZ|a\S\b\X21\`))
	field := conventional.Segment("ZZZ").Field(1)
	if got := string(conventional.Raw(field.Span)); got != `a\S\b\X21\` {
		t.Errorf("Raw = %q, want the encoded original", got)
	}
	if got := conventional.Value(field.Span); got != "a^b!" {
		t.Errorf("Value = %q, want %q", got, "a^b!")
	}

	nonstandard := Parse([]byte("MSH#*+!%#APP#FAC\rZZZ#a!S!b"))
	field = nonstandard.Segment("ZZZ").Field(1)
	if got := nonstandard.Value(field.Span); got != "a*b" {
		t.Errorf("Value = %q, want %q", got, "a*b")
	}

	// A message declaring no escape character decodes to its raw text.
	short := Parse([]byte("MSH|^~|APP|FAC\rZZZ|a\\S\\b"))
	field = short.Segment("ZZZ").Field(1)
	if got, raw := short.Value(field.Span), string(short.Raw(field.Span)); got != raw {
		t.Errorf("Value = %q, want the raw text %q", got, raw)
	}
}

func TestEncodeIsTheInverseOfDecode(t *testing.T) {
	values := []string{
		"",
		"plain text",
		"a|b",
		`a\b`,
		"a^b&c~d|e",
		`\F\ already looks encoded`,
		"unicode: café ✓",
		"trailing delimiter|",
		"|^~\\&#*+!%",
		"\x00\x01 binary-ish",
	}
	sets := []struct {
		name       string
		delimiters Delimiters
	}{
		{"conventional", StandardDelimiters()},
		{"nonstandard", nonstandardDelimiters()},
	}
	for _, set := range sets {
		for _, value := range values {
			t.Run(set.name+"/"+strings.ReplaceAll(value, "/", "_"), func(t *testing.T) {
				encoded := set.delimiters.Encode(value)
				if got := set.delimiters.Decode([]byte(encoded)); got != value {
					t.Errorf("Decode(Encode(%q)) = %q", value, got)
				}
			})
		}
	}
}

func TestEncodeEscapesDelimitersAndTheEscapeCharacter(t *testing.T) {
	tests := []struct {
		name       string
		delimiters Delimiters
		text       string
		want       string
	}{
		{"field separator", StandardDelimiters(), "a|b", `a\F\b`},
		{"component separator", StandardDelimiters(), "a^b", `a\S\b`},
		{"subcomponent separator", StandardDelimiters(), "a&b", `a\T\b`},
		{"repetition separator", StandardDelimiters(), "a~b", `a\R\b`},
		{"escape character", StandardDelimiters(), `a\b`, `a\E\b`},
		{"nonstandard field separator", nonstandardDelimiters(), "a#b", "a!F!b"},
		{"nonstandard escape character", nonstandardDelimiters(), "a!b", "a!E!b"},
		{"conventional characters are ordinary content", nonstandardDelimiters(), `a|^~\&b`, `a|^~\&b`},
		{"nothing to escape", StandardDelimiters(), "plain", "plain"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.delimiters.Encode(tc.text); got != tc.want {
				t.Errorf("Encode(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}

	// With no escape character declared there is no sequence to write, so
	// encoding leaves the text alone rather than inventing a delimiter.
	short := Delimiters{Field: '|', Component: Declared('^')}
	if got := short.Encode("a|b"); got != "a|b" {
		t.Errorf("Encode without an escape character = %q, want the text unchanged", got)
	}
}
