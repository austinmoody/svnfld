package spec

import (
	"reflect"
	"testing"

	"github.com/austinmoody/svnfld/hl7"
)

// header builds a one-segment message with the given MSH-12 text.
func header(msh12 string) string {
	return "MSH|^~\\&|APP|FAC|||20240101||ADT^A01|1|P|" + msh12
}

func countUnknownVersion(msg *hl7.Message) int {
	n := 0
	for _, d := range msg.Diagnostics {
		if d.Kind == hl7.DiagnosticUnknownVersion {
			n++
		}
	}
	return n
}

func TestDetectVersion(t *testing.T) {
	tests := []struct {
		name         string
		input        []byte
		want         Detection
		wantSpan     bool // the diagnostic, when added, carries a span
		wantSpanText string
	}{
		{
			name:  "exact match",
			input: []byte(header("2.5.1")),
			want:  Detection{Version: "2.5.1", Declared: "2.5.1"},
		},
		{
			name:  "VID with extra components",
			input: []byte(header("2.4^USA^^")),
			want:  Detection{Version: "2.4", Declared: "2.4"},
		},
		{
			name:  "2.4 is not remapped",
			input: []byte(header("2.4")),
			want:  Detection{Version: "2.4", Declared: "2.4"},
		},
		{
			name:  "2.3 is 2.3",
			input: []byte(header("2.3")),
			want:  Detection{Version: "2.3", Declared: "2.3"},
		},
		{
			name:  "whitespace tolerated",
			input: []byte(header(" 2.5 ")),
			want:  Detection{Version: "2.5", Declared: "2.5"},
		},
		{
			name:  "trailing segment",
			input: []byte(header("2.3.1") + "\rPID|1||X"),
			want:  Detection{Version: "2.3.1", Declared: "2.3.1"},
		},
		{
			name:         "unshipped 2.7",
			input:        []byte(header("2.7")),
			want:         Detection{Version: "2.5.1", Declared: "2.7", Fallback: true},
			wantSpan:     true,
			wantSpanText: "2.7",
		},
		{
			name:         "unshipped 2.7 with components",
			input:        []byte(header("2.7^USA")),
			want:         Detection{Version: "2.5.1", Declared: "2.7", Fallback: true},
			wantSpan:     true,
			wantSpanText: "2.7^USA",
		},
		{
			name:         "prefixed v2.5.1",
			input:        []byte(header("v2.5.1")),
			want:         Detection{Version: "2.5.1", Declared: "v2.5.1", Fallback: true},
			wantSpan:     true,
			wantSpanText: "v2.5.1",
		},
		{
			name:         "garbage bytes in MSH-12",
			input:        []byte(header("\x00\xff")),
			want:         Detection{Version: "2.5.1", Declared: "\x00\xff", Fallback: true},
			wantSpan:     true,
			wantSpanText: "\x00\xff",
		},
		{
			name:         "empty MSH-12",
			input:        []byte(header("")),
			want:         Detection{Version: "2.5.1", Declared: "", Fallback: true},
			wantSpan:     true,
			wantSpanText: "",
		},
		{
			name:  "MSH ends at field 11",
			input: []byte("MSH|^~\\&|APP|FAC|||20240101||ADT^A01|1|P"),
			want:  Detection{Version: "2.5.1", Declared: "", Fallback: true},
		},
		{
			name:  "no MSH",
			input: []byte("|||||"),
			want:  Detection{Version: "2.5.1", Declared: "", Fallback: true},
		},
		{
			name:  "PID only",
			input: []byte("PID|1||12345^^^FAC^MR"),
			want:  Detection{Version: "2.5.1", Declared: "", Fallback: true},
		},
		{
			name:  "empty input",
			input: []byte(""),
			want:  Detection{Version: "2.5.1", Declared: "", Fallback: true},
		},
		{
			name:  "binary garbage",
			input: []byte{0x00, 0xFF, 0xFE, 0x0B, 'h', 'a', 'l', 'f', 0x0D, 0x80},
			want:  Detection{Version: "2.5.1", Declared: "", Fallback: true},
		},
		{
			name:  "nonstandard delimiters",
			input: []byte("MSH#*+!%#WEIRDAPP#WEIRDFAC###20240101120000##ADT*A04#NSD-1#P#2.5"),
			want:  Detection{Version: "2.5", Declared: "2.5"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := hl7.Parse(tc.input)
			before := len(msg.Diagnostics)
			source := string(msg.Source)

			got := DetectVersion(msg)
			if got != tc.want {
				t.Errorf("DetectVersion = %+v, want %+v", got, tc.want)
			}
			if string(msg.Source) != source {
				t.Error("detection must not touch the source")
			}

			added := len(msg.Diagnostics) - before
			if tc.want.Fallback {
				if added != 1 || countUnknownVersion(msg) != 1 {
					t.Fatalf("fallback must add exactly one unknownVersion diagnostic; added %d, total %d", added, countUnknownVersion(msg))
				}
				d := msg.Diagnostics[len(msg.Diagnostics)-1]
				if d.Kind != hl7.DiagnosticUnknownVersion || d.Message == "" {
					t.Errorf("diagnostic = %v", d)
				}
				if tc.wantSpan {
					if d.Span == nil {
						t.Fatal("diagnostic must span MSH-12")
					}
					if text := string(msg.Raw(*d.Span)); text != tc.wantSpanText {
						t.Errorf("diagnostic span covers %q, want %q", text, tc.wantSpanText)
					}
				} else if d.Span != nil {
					t.Errorf("diagnostic must have a nil span when MSH-12 is absent, got %v", *d.Span)
				}
			} else if added != 0 {
				t.Errorf("a shipped version must add no diagnostics, added %d", added)
			}

			// Existing parse diagnostics stay, in order.
			if len(msg.Diagnostics) < before {
				t.Error("existing diagnostics were dropped")
			}

			// Idempotence: a second call answers the same and adds nothing.
			again := DetectVersion(msg)
			if again != got {
				t.Errorf("second DetectVersion = %+v, want %+v", again, got)
			}
			if n := countUnknownVersion(msg); n != map[bool]int{true: 1, false: 0}[tc.want.Fallback] {
				t.Errorf("after two calls there are %d unknownVersion diagnostics", n)
			}
		})
	}
}

func TestDetectVersionNilMessage(t *testing.T) {
	got := DetectVersion(nil)
	want := Detection{Version: "2.5.1", Fallback: true}
	if got != want {
		t.Errorf("DetectVersion(nil) = %+v, want %+v", got, want)
	}
}

func TestDetectVersionWithOverride(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		override string
		want     Detection
		wantErr  bool
		wantDiag int
	}{
		{
			name: "override wins over 2.3", input: header("2.3"), override: "2.5.1",
			want: Detection{Version: "2.5.1", Declared: "2.3"},
		},
		{
			name: "override on unknown declared adds no diagnostic", input: header("2.9"), override: "2.4",
			want: Detection{Version: "2.4", Declared: "2.9"},
		},
		{
			name: "override on missing MSH-12", input: "MSH|^~\\&|A|B|||20240101||ADT^A01|1|P", override: "2.3.1",
			want: Detection{Version: "2.3.1", Declared: ""},
		},
		{
			name: "empty override detects normally", input: header("2.4"), override: "",
			want: Detection{Version: "2.4", Declared: "2.4"},
		},
		{
			name: "empty override falls back normally", input: header("2.9"), override: "",
			want: Detection{Version: "2.5.1", Declared: "2.9", Fallback: true}, wantDiag: 1,
		},
		{name: "invalid override 2.9", input: header("2.5.1"), override: "2.9", wantErr: true},
		{name: "invalid override 2.6", input: header("2.5.1"), override: "2.6", wantErr: true},
		{name: "invalid override on unknown message", input: header("2.9"), override: "2.7", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := hl7.Parse([]byte(tc.input))
			before := append([]hl7.Diagnostic(nil), msg.Diagnostics...)

			got, err := DetectVersionWithOverride(msg, tc.override)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error for override %q", tc.override)
				}
				if got != (Detection{}) {
					t.Errorf("error must come with a zero Detection, got %+v", got)
				}
				if !reflect.DeepEqual(msg.Diagnostics, before) {
					t.Error("an invalid override must leave the message unchanged")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("Detection = %+v, want %+v", got, tc.want)
			}
			if n := len(msg.Diagnostics) - len(before); n != tc.wantDiag {
				t.Errorf("added %d diagnostics, want %d", n, tc.wantDiag)
			}
		})
	}
}

func TestForMessage(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantVersion string
		wantFall    bool
	}{
		{"declared 2.3", header("2.3"), "2.3", false},
		{"declared 2.5.1", header("2.5.1"), "2.5.1", false},
		{"empty input", "", "2.5.1", true},
		{"unknown 2.8", header("2.8"), "2.5.1", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := hl7.Parse([]byte(tc.input))
			dict, det := ForMessage(msg)
			if dict == nil {
				t.Fatal("ForMessage must never return a nil dictionary")
			}
			if dict.Version != tc.wantVersion || det.Version != tc.wantVersion {
				t.Errorf("dictionary %s, detection %s; want %s", dict.Version, det.Version, tc.wantVersion)
			}
			if det.Fallback != tc.wantFall {
				t.Errorf("Fallback = %v, want %v", det.Fallback, tc.wantFall)
			}
			if dict != mustLoad(t, tc.wantVersion) {
				t.Error("ForMessage must hand out the cached dictionary")
			}
		})
	}
}
