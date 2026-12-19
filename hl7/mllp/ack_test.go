package mllp

import (
	"bytes"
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
