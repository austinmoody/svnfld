package mllp

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// pinClock makes MSH-7 and MSH-10 deterministic for the test's duration.
func pinClock(t *testing.T) {
	t.Helper()
	oldClock, oldID := Clock, ControlID
	Clock = func() time.Time { return time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC) }
	ControlID = func() string { return "ACK1" }
	t.Cleanup(func() { Clock, ControlID = oldClock, oldID })
}

func TestClassify(t *testing.T) {
	ack := func(code string) *hl7.Message {
		return hl7.Parse([]byte("MSH|^~\\&|A|B|C|D|20240101||ACK^A01|X1|P|2.5.1\rMSA|" + code + "|CTL9|some text\r"))
	}
	tests := []struct {
		name      string
		msg       *hl7.Message
		wantCode  Code
		wantClass Class
		wantID    string
	}{
		{"AA", ack("AA"), AA, Accepted, "CTL9"},
		{"CA", ack("CA"), CA, Accepted, "CTL9"},
		{"AE", ack("AE"), AE, Errored, "CTL9"},
		{"CE", ack("CE"), CE, Errored, "CTL9"},
		{"AR", ack("AR"), AR, Rejected, "CTL9"},
		{"CR", ack("CR"), CR, Rejected, "CTL9"},
		{"lower case", ack("aa"), "aa", Malformed, "CTL9"},
		{"unknown XX", ack("XX"), "XX", Malformed, "CTL9"},
		{"empty MSA-1", ack(""), "", Malformed, "CTL9"},
		{"no MSA", hl7.Parse([]byte("MSH|^~\\&|A|B|C|D|20240101||ACK|X1|P|2.5.1\r")), "", Malformed, ""},
		{"empty input", hl7.Parse(nil), "", Malformed, ""},
		{"garbage", hl7.Parse(corpus(t, "garbage.hl7")), "", Malformed, ""},
		{"nil", nil, "", Malformed, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.msg)
			if got.Code != tc.wantCode || got.Class != tc.wantClass || got.ControlID != tc.wantID {
				t.Errorf("Classify = %+v, want code %q class %v id %q", got, tc.wantCode, tc.wantClass, tc.wantID)
			}
		})
	}
	t.Run("rsp_k11 fixture", func(t *testing.T) {
		got := Classify(hl7.Parse(corpus(t, "rsp_k11.hl7")))
		if got.Class != Accepted || got.Code != AA || got.ControlID != "793543" {
			t.Errorf("Classify(rsp_k11) = %+v", got)
		}
	})
	t.Run("text decoded", func(t *testing.T) {
		got := Classify(hl7.Parse([]byte("MSH|^~\\&|A\rMSA|AE|C|bad\\F\\value\r")))
		if got.Text != "bad|value" {
			t.Errorf("Text = %q, want decoded", got.Text)
		}
	})
}

func TestBuildACK(t *testing.T) {
	pinClock(t)
	v := func(m *hl7.Message, p string) string { return value(m, p) }
	tests := []struct {
		name    string
		src     []byte
		code    Code
		text    string
		want    map[string]string // path → expected decoded value in the ACK
		wantRaw map[string]string // path → expected raw bytes in the ACK
		wantDel hl7.Delimiters
	}{
		{
			name: "vxu_v04", src: corpus(t, "vxu_v04.hl7"), code: AA,
			want:    map[string]string{"MSH-9.1": "ACK", "MSH-9.2": "V04", "MSA-1": "AA", "MSH-12": "2.5.1", "MSH-7": "20240102030405", "MSH-10": "ACK1", "MSH-11": "P"},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "adt_a01", src: corpus(t, "adt_a01.hl7"), code: AE, text: "no such patient",
			want:    map[string]string{"MSH-9.1": "ACK", "MSH-9.2": "A01", "MSA-1": "AE", "MSA-3": "no such patient"},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "nonstandard delimiters", src: corpus(t, "nonstandard_delims.hl7"), code: AA,
			want:    map[string]string{"MSH-9.1": "ACK", "MSH-9.2": "K11", "MSA-1": "AA", "MSA-2": "7731029", "MSH-3": "MYEHR", "MSH-5": "MYIIS", "MSH-6": "MyStateIIS"},
			wantDel: hl7.Delimiters{Field: '#', Component: hl7.Declared('*'), Repetition: hl7.Declared('+'), Escape: hl7.Declared('!'), Subcomponent: hl7.Declared('%')},
		},
		{
			name: "no MSH", src: []byte("PID|1||123\r"), code: AA,
			want:    map[string]string{"MSH-9.1": "ACK", "MSA-1": "AA", "MSA-2": "", "MSH-11": "P"},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "short MSH-2", src: []byte("MSH|^~|APP|FAC|||20240101||ADT^A01|SHORT1|T|2.4\r"), code: AR,
			want:    map[string]string{"MSH-9.1": "ACK", "MSA-1": "AR", "MSA-2": "SHORT1", "MSH-11": "T", "MSH-12": "2.4"},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "text with delimiters", src: corpus(t, "vxu_v04.hl7"), code: AE, text: "bad|value^here~x&y\\z",
			want:    map[string]string{"MSA-1": "AE", "MSA-3": "bad|value^here~x&y\\z"},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "empty input", src: nil, code: AA,
			want:    map[string]string{"MSH-9.1": "ACK", "MSA-1": "AA", "MSA-2": ""},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "binary garbage", src: corpus(t, "garbage.hl7"), code: AA,
			want:    map[string]string{"MSH-9.1": "ACK", "MSA-1": "AA", "MSA-2": ""},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			// A decoded field separator in an echoed value must not add a field.
			name: "field separator in echoed values", src: []byte(`MSH|^~\&|A\F\1|B\F\2|C\F\3|D\F\4|20240101||ADT^A\F\01|M\F\1|P\F\5|2\F\5` + "\r"), code: AA,
			want:    map[string]string{"MSH-3": "C|3", "MSH-4": "D|4", "MSH-5": "A|1", "MSH-6": "B|2", "MSH-9.2": "A|01", "MSH-11": "P|5", "MSH-12": "2|5", "MSA-2": "M|1"},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "no trigger event or processing ID", src: []byte("MSH|^~\\&|A|B|C|D|20240101||ADT|MSG001||2.5.1\r"), code: AA,
			want:    map[string]string{"MSH-9": "ACK", "MSH-9.2": "", "MSH-11": "P", "MSA-1": "AA", "MSA-2": "MSG001", "MSA-3": ""},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "code and control ID", src: []byte("MSH|^~\\&|A|B|C|D|20240101||ADT^A01|MSG001|P|2.5.1\r"), code: AA,
			want:    map[string]string{"MSA-1": "AA", "MSA-2": "MSG001", "MSA-3": ""},
			wantDel: hl7.StandardDelimiters(),
		},
		{
			name: "control ID with a delimiter", src: []byte(`MSH|^~\&|A|B|C|D|20240101||ADT^A01|A\T\B|P|2.5.1` + "\r"), code: AA,
			want:    map[string]string{"MSA-2": "A&B"},
			wantRaw: map[string]string{"MSA-2": `A\T\B`},
			wantDel: hl7.StandardDelimiters(),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			received := hl7.Parse(tc.src)
			out := BuildACK(received, tc.code, tc.text)
			ack := hl7.Parse(out)
			if len(ack.Diagnostics) != 0 {
				t.Errorf("ACK has diagnostics %v:\n%q", ack.Diagnostics, out)
			}
			if ack.Delimiters != tc.wantDel {
				t.Errorf("delimiters = %+v, want %+v", ack.Delimiters, tc.wantDel)
			}
			for path, want := range tc.want {
				if got := v(ack, path); got != want {
					t.Errorf("%s = %q, want %q\n%q", path, got, want, out)
				}
			}
			for path, want := range tc.wantRaw {
				p, err := hl7.ParsePath(path)
				if err != nil {
					t.Fatal(err)
				}
				matches := ack.Resolve(p)
				if len(matches) == 0 {
					t.Errorf("%s not found in ACK: %q", path, out)
					continue
				}
				if got := string(ack.Raw(matches[0].Span)); got != want {
					t.Errorf("raw %s = %q, want %q\n%q", path, got, want, out)
				}
			}
			// Sender/receiver swap.
			if v(ack, "MSH-3") != v(received, "MSH-5") || v(ack, "MSH-4") != v(received, "MSH-6") ||
				v(ack, "MSH-5") != v(received, "MSH-3") || v(ack, "MSH-6") != v(received, "MSH-4") {
				t.Errorf("MSH-3..6 not swapped: ack %q", out)
			}
			if !bytes.HasSuffix(out, []byte("\r")) || bytes.Count(out, []byte("\r")) != 2 {
				t.Errorf("ACK should be exactly two CR-terminated segments: %q", out)
			}
		})
	}
}

func TestBuildACKNil(t *testing.T) {
	ack := hl7.Parse(BuildACK(nil, AA, ""))
	if Classify(ack).Class != Accepted {
		t.Error("nil received message should still yield a parseable AA")
	}
}

func TestBuildACKRoundTrip(t *testing.T) {
	fixtures := []string{"adt_a01.hl7", "oru_r01_v24.hl7", "vxu_v04.hl7", "oru_r01.hl7", "rsp_k11.hl7", "mdm_t02.hl7", "crlf_endings.hl7", "nonstandard_delims.hl7", "truncated.hl7", "garbage.hl7", "batch.hl7"}
	codes := []struct {
		code Code
		want Class
	}{{AA, Accepted}, {CA, Accepted}, {AE, Errored}, {CE, Errored}, {AR, Rejected}, {CR, Rejected}}
	for _, name := range fixtures {
		received := hl7.Parse(corpus(t, name))
		for _, c := range codes {
			t.Run(name+"/"+string(c.code), func(t *testing.T) {
				r := Classify(hl7.Parse(BuildACK(received, c.code, "t")))
				if r.Class != c.want || r.Code != c.code {
					t.Errorf("got %+v, want %v", r, c.want)
				}
				if want := value(received, "MSH-10"); r.ControlID != want {
					t.Errorf("ControlID = %q, want %q", r.ControlID, want)
				}
			})
		}
	}
}

// assertACKWellFormed checks the framing guarantee: the built ACK has exactly
// two CR bytes and no LF, 0x0B, or 0x1C, and once framed reads back with a
// Reader as exactly one message of two segments. It returns the parsed ACK.
func assertACKWellFormed(t *testing.T, out []byte) *hl7.Message {
	t.Helper()
	if n := bytes.Count(out, []byte{'\r'}); n != 2 {
		t.Errorf("ACK has %d CR bytes, want exactly 2: %q", n, out)
	}
	for _, b := range []byte{'\n', 0x0B, 0x1C} {
		if bytes.IndexByte(out, b) >= 0 {
			t.Errorf("ACK contains raw byte %#02x: %q", b, out)
		}
	}
	rd := NewReader(bytes.NewReader(Frame(out)))
	msg, err := rd.ReadMessage()
	if err != nil {
		t.Fatalf("reading framed ACK: %v (out %q)", err, out)
	}
	if _, err := rd.ReadMessage(); err != io.EOF {
		t.Errorf("second ReadMessage err = %v, want io.EOF: ACK framed as more than one message: %q", err, out)
	}
	ack := hl7.Parse(msg)
	if len(ack.Segments) != 2 {
		t.Errorf("ACK has %d segments, want 2: %q", len(ack.Segments), out)
	}
	return ack
}

// TestBuildACKEncodesStructuralBytes poisons every echoed field, the MSA-3
// text, the code, and the ControlID result with CR, LF, 0x0B, and 0x1C, plus
// raw 0x0B and a lone 0x1C in MSH-10, and asserts the ACK stays two
// CR-terminated segments in one frame and every value still decodes equal.
func TestBuildACKEncodesStructuralBytes(t *testing.T) {
	pinClock(t)
	// escapedPayload decodes to a value holding all four structural bytes.
	const escapedPayload = `P\X0D\\X0A\\X0B\\X1C\Q`
	const wantDecoded = "P\r\n\x0b\x1cQ"

	// MSH-3..MSH-12 in order after "MSH|^~\&|".
	plain := []string{"A", "B", "C", "D", "20240101", "", "ADT^A01", "MSG1", "P", "2.5.1"}
	build := func(vals []string) []byte {
		return []byte("MSH|^~\\&|" + strings.Join(vals, "|") + "\r")
	}
	echoes := []struct {
		path    string // received path to poison
		index   int    // position in vals
		ackPath string // where the value is echoed in the ACK
	}{
		{"MSH-3", 0, "MSH-5"},
		{"MSH-4", 1, "MSH-6"},
		{"MSH-5", 2, "MSH-3"},
		{"MSH-6", 3, "MSH-4"},
		{"MSH-9.2", 6, "MSH-9.2"},
		{"MSH-10", 7, "MSA-2"},
		{"MSH-11", 8, "MSH-11"},
		{"MSH-12", 9, "MSH-12"},
	}
	for _, f := range echoes {
		t.Run("echo "+f.path, func(t *testing.T) {
			vals := append([]string(nil), plain...)
			if f.path == "MSH-9.2" {
				vals[6] = "ADT^" + escapedPayload
			} else {
				vals[f.index] = escapedPayload
			}
			received := hl7.Parse(build(vals))
			out := BuildACK(received, AA, "")
			ack := assertACKWellFormed(t, out)
			if got, want := value(ack, f.ackPath), value(received, f.path); got != want {
				t.Errorf("echoed %s = %q, want received %s = %q (out %q)", f.ackPath, got, f.path, want, out)
			}
			if got := value(ack, f.ackPath); got != wantDecoded {
				t.Errorf("echoed %s decoded = %q, want %q", f.ackPath, got, wantDecoded)
			}
		})
	}

	t.Run("raw 0x0B and lone 0x1C in MSH-10", func(t *testing.T) {
		vals := append([]string(nil), plain...)
		vals[7] = "A\x0bB\x1cC" // raw bytes in the received source
		received := hl7.Parse(build(vals))
		want := value(received, "MSH-10")
		if want != "A\x0bB\x1cC" {
			t.Fatalf("received MSH-10 decoded to %q, want the raw bytes kept", want)
		}
		out := BuildACK(received, AA, "")
		ack := assertACKWellFormed(t, out)
		if got := value(ack, "MSA-2"); got != want {
			t.Errorf("MSA-2 = %q, want %q (out %q)", got, want, out)
		}
	})

	t.Run("MSA-3 text", func(t *testing.T) {
		received := hl7.Parse(build(plain))
		text := "line1\r\nline2\x0b\x1c"
		out := BuildACK(received, AE, text)
		ack := assertACKWellFormed(t, out)
		if got := value(ack, "MSA-3"); got != text {
			t.Errorf("MSA-3 = %q, want %q (out %q)", got, text, out)
		}
	})

	t.Run("code", func(t *testing.T) {
		received := hl7.Parse(build(plain))
		code := Code("A\rB\nC\x0bD\x1cE")
		out := BuildACK(received, code, "")
		ack := assertACKWellFormed(t, out)
		if got := Classify(ack).Code; got != code {
			t.Errorf("MSA-1 = %q, want %q (out %q)", got, code, out)
		}
	})

	t.Run("ControlID result", func(t *testing.T) {
		old := ControlID
		ControlID = func() string { return "ID\r\n\x0b\x1c" }
		t.Cleanup(func() { ControlID = old })
		received := hl7.Parse(build(plain))
		out := BuildACK(received, AA, "")
		ack := assertACKWellFormed(t, out)
		if got, want := value(ack, "MSH-10"), "ID\r\n\x0b\x1c"; got != want {
			t.Errorf("MSH-10 = %q, want %q (out %q)", got, want, out)
		}
	})
}

// TestBuildACKRejectsUnsafeDelimiters builds messages whose declared
// delimiters cannot safely carry an acknowledgement and asserts the ACK
// falls back to the standard |^~\& set and still frames as one message with
// an MSA segment.
func TestBuildACKRejectsUnsafeDelimiters(t *testing.T) {
	pinClock(t)
	// msg builds an MSH using fs as the field separator and enc as MSH-2.
	msg := func(fs byte, enc string) []byte {
		return []byte("MSH" + string(fs) + enc + string(fs) + "A" + string(fs) + "B" + string(fs) + "C" + string(fs) + "D" +
			string(fs) + "20240101" + string(fs) + "" + string(fs) + "ADT^A01" + string(fs) + "MSG1" + string(fs) + "P" + string(fs) + "2.5.1\r")
	}
	tests := []struct {
		name string
		src  []byte
	}{
		{"field separator 0x1C", msg(0x1C, "^~\\&")},
		{"subcomponent delimiter 0x0B", msg('|', "^~\\\x0b")},
		{"escape character X", msg('|', "^~X&")},
		{"escape character x", msg('|', "^~x&")},
		{"escape character 0", msg('|', "^~0&")},
		{"repeated delimiter", msg('|', "^^^^")},
		{"space as field separator", msg(' ', "^~\\&")},
		{"field separator above 0x7E", msg(0x7F, "^~\\&")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			received := hl7.Parse(tc.src)
			out := BuildACK(received, AA, "")
			ack := assertACKWellFormed(t, out)
			if ack.Delimiters != hl7.StandardDelimiters() {
				t.Errorf("ACK delimiters = %+v, want standard |^~\\& (out %q)", ack.Delimiters, out)
			}
			if ack.Segment("MSA") == nil {
				t.Errorf("ACK has no MSA segment: %q", out)
			}
			if got := value(ack, "MSA-2"); got != "MSG1" {
				t.Errorf("MSA-2 = %q, want MSG1 (out %q)", got, out)
			}
		})
	}
}

// FuzzBuildACK asserts the framing guarantee for any received message: the
// ACK has exactly two CR bytes and no LF, 0x0B, or 0x1C, and the framed
// result reads back as exactly one message of two segments. CI fuzzes only
// FuzzParse, so this target runs its seeds in a normal test run.
func FuzzBuildACK(f *testing.F) {
	for _, name := range []string{"adt_a01.hl7", "oru_r01_v24.hl7", "vxu_v04.hl7", "oru_r01.hl7", "rsp_k11.hl7", "mdm_t02.hl7", "crlf_endings.hl7", "nonstandard_delims.hl7", "truncated.hl7", "garbage.hl7", "batch.hl7"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "corpus", name))
		if err != nil {
			f.Fatal(err) // a renamed fixture must fail loudly, not drop its seed
		}
		f.Add(b)
	}
	// The cases from the table tests above: escaped and raw structural bytes
	// in echoed fields, and unsafe declared delimiters.
	for _, p := range []string{
		"",
		"PID|1||123\r",
		`MSH|^~\&|A|B|C|D|20240101||ADT^A01|X\X1C\\X0D\\X0B\MSH\X0D\ZZZ|P|2.5.1` + "\r",
		"MSH|^~\\&|A|B|C|D|20240101||ADT^A01|A\x0bB\x1cC|P|2.5.1\r",
		`MSH|^~\&|P\X0D\\X0A\\X0B\\X1C\Q|B|C|D|20240101||ADT^A01|MSG1|P|2.5.1` + "\r",
		"MSH\x1c^~\\&\x1cA\x1cB\x1cC\x1cD\x1c20240101\x1c\x1cADT^A01\x1cMSG1\x1cP\x1c2.5.1\r",
		"MSH|^~X&|A|B|C|D|20240101||ADT^A01|MSG1|P|2.5.1\r",
		"MSH|^^^^|A|B|C|D|20240101||ADT^A01|MSG1|P|2.5.1\r",
		"MSH|^~|A|B|C|D|20240101||ADT^A01|MSG1|P|2.4\r",
	} {
		f.Add([]byte(p))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		out := BuildACK(hl7.Parse(src), Code("AE\r\n\x0b\x1c"), "text\r\n\x0b\x1c")
		if n := bytes.Count(out, []byte{'\r'}); n != 2 {
			t.Fatalf("ACK has %d CR bytes, want exactly 2 (src %q): %q", n, src, out)
		}
		for _, b := range []byte{'\n', 0x0B, 0x1C} {
			if bytes.IndexByte(out, b) >= 0 {
				t.Fatalf("ACK contains raw byte %#02x (src %q): %q", b, src, out)
			}
		}
		rd := NewReader(bytes.NewReader(Frame(out)))
		msg, err := rd.ReadMessage()
		if err != nil {
			t.Fatalf("reading framed ACK: %v (src %q, out %q)", err, src, out)
		}
		if _, err := rd.ReadMessage(); err != io.EOF {
			t.Fatalf("ACK framed as more than one message: %v (src %q, out %q)", err, src, out)
		}
		if ack := hl7.Parse(msg); len(ack.Segments) != 2 {
			t.Fatalf("ACK has %d segments, want 2 (src %q, out %q)", len(ack.Segments), src, out)
		}
	})
}
