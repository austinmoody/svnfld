package termtext

import (
	"fmt"
	"strings"
	"testing"
)

func TestValue(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"Müller 山田", "Müller 山田"}, // printable multi-byte passes through
		{`a\b`, `a\b`},             // a backslash is not escaped
		{"\t", `\t`},
		{"\xff", `\xff`}, // invalid UTF-8 byte
		{"a\xc3", `a\xc3`},
		{"\x7f", `\x7f`}, // DEL
	}
	// Every C0 character: 0x09 is \t, the rest are \xNN.
	for c := 0x00; c < 0x20; c++ {
		want := fmt.Sprintf(`\x%02x`, c)
		if c == 0x09 {
			want = `\t`
		}
		tests = append(tests, struct{ in, want string }{string([]byte{byte(c)}), want})
	}
	// Every C1 control character.
	for r := 0x80; r < 0xa0; r++ {
		tests = append(tests, struct{ in, want string }{string([]byte{byte(0xc2), byte(0x80 + r - 0x80)}), fmt.Sprintf(`\u%04x`, r)})
	}
	for _, tc := range tests {
		if got := Value([]byte(tc.in)); got != tc.want {
			t.Errorf("Value(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMessage(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"empty", "", ""},
		{"no terminator", "MSH|a", "MSH|a"},
		{"cr", "MSH|a\rPID|b", "MSH|a\nPID|b"},
		{"cr trailing", "MSH|a\rPID|b\r", "MSH|a\nPID|b"},
		{"lf", "MSH|a\nPID|b", "MSH|a\nPID|b"},
		{"lf trailing", "MSH|a\nPID|b\n", "MSH|a\nPID|b"},
		{"crlf", "MSH|a\r\nPID|b\r\n", "MSH|a\nPID|b"},
		{"mixed endings", "MSH|a\rPID|b\nOBX|c\r\n", "MSH|a\nPID|b\nOBX|c"},
		{"control byte in a line", "MSH|a\x1bb\rPID|b", `MSH|a\x1bb` + "\nPID|b"},
		{"del and c1 in a line", "A\x7fB\xc2\x85C", `A\x7fB\u0085C`},
		{"invalid utf8", "A\xffB", `A\xffB`},
		{"empty line between terminators kept", "a\r\rb", "a\n\nb"},
		{"printable multi-byte", "Müller 山田\r", "Müller 山田"},
		{"two trailing CRs leave no empty line", "MSH|a\r\r", "MSH|a"},
		{"trailing CR CR after last segment", "MSH|a\rPID|b\r\r", "MSH|a\nPID|b"},
		{"trailing CRLF CRLF", "MSH|a\r\n\r\n", "MSH|a"},
		{"trailing LF LF", "a\n\n", "a"},
		{"only terminators", "\r\r\n", ""},
		{"interior blank line kept amid trailing drop", "a\r\r\rb\r\r", "a\n\n\nb"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Message([]byte(tc.in)); got != tc.want {
				t.Errorf("Message(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestMessageNoControlBytesLeft guards the contract: apart from the LF joins,
// no control byte survives.
func TestMessageNoControlBytesLeft(t *testing.T) {
	in := "a\x00b\x1b]0;x\x07\rc\x7fd\xc2\x85\r\n"
	got := Message([]byte(in))
	for i := 0; i < len(got); i++ {
		if got[i] < 0x20 && got[i] != '\n' || got[i] == 0x7f {
			t.Fatalf("Message left control byte %#x in %q", got[i], got)
		}
	}
	if !strings.HasPrefix(got, `a\x00b\x1b]0;x\x07`) {
		t.Errorf("escapes missing: %q", got)
	}
}
