package mllp

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/austinmoody/svnfld/hl7"
)

func corpus(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "corpus", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mllpFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "mllp", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFrame(t *testing.T) {
	crlf := []byte("MSH|^~\\&|A\r\nPID|1\r\n")
	tests := []struct {
		name string
		in   []byte
		want []byte
	}{
		{"standard", []byte("MSH|^~\\&|A\r"), []byte("\x0bMSH|^~\\&|A\r\x1c\r")},
		{"crlf preserved", crlf, append(append([]byte{0x0b}, crlf...), 0x1c, 0x0d)},
		{"empty", nil, []byte{0x0b, 0x1c, 0x0d}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Frame(tc.in); !bytes.Equal(got, tc.want) {
				t.Errorf("Frame(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// readAll drains a Reader, returning every message and the terminal error.
func readAll(rd *Reader) ([][]byte, error) {
	var msgs [][]byte
	for {
		m, err := rd.ReadMessage()
		if err != nil {
			return msgs, err
		}
		msgs = append(msgs, m)
	}
}

func TestReader(t *testing.T) {
	msg := []byte("MSH|^~\\&|A|B|||20240101||ADT^A01|CTL1|P|2.5.1\rPID|1\r")
	garbage := []byte{0x00, 0xff, 0x0b, 0x1c, 0x1c, 0x0d}
	tests := []struct {
		name     string
		stream   []byte
		oneByte  bool
		maxSize  int
		want     [][]byte
		wantErr  error // errors.Is target for the terminal error
		wantEOF  bool  // terminal error is exactly io.EOF
		wantUEOF bool  // terminal error wraps io.ErrUnexpectedEOF
	}{
		{name: "one frame one read", stream: Frame(msg), want: [][]byte{msg}, wantEOF: true},
		{name: "one frame one byte per read", stream: Frame(msg), oneByte: true, want: [][]byte{msg}, wantEOF: true},
		{name: "two frames one read", stream: append(Frame(msg), Frame([]byte("MSH|^~\\&|B\r"))...), want: [][]byte{msg, []byte("MSH|^~\\&|B\r")}, wantEOF: true},
		{name: "leading garbage", stream: append([]byte("junk\x00\xff "), Frame(msg)...), want: [][]byte{msg}, wantEOF: true},
		{name: "ends mid frame", stream: Frame(msg)[:20], want: nil, wantUEOF: true},
		{name: "ends mid frame after one good", stream: append(Frame(msg), 0x0b, 'M', 'S'), want: [][]byte{msg}, wantUEOF: true},
		{name: "empty stream", stream: nil, want: nil, wantEOF: true},
		{name: "only garbage", stream: []byte("nothing framed here"), want: nil, wantEOF: true},
		{name: "empty frame", stream: Frame(nil), want: [][]byte{{}}, wantEOF: true},
		{name: "binary garbage inside", stream: Frame(garbage[:2]), want: [][]byte{garbage[:2]}, wantEOF: true},
		{name: "lone 0x1C is data", stream: Frame([]byte{'a', 0x1c, 'b'}), want: [][]byte{{'a', 0x1c, 'b'}}, wantEOF: true},
		{name: "0x1C run is data", stream: append([]byte{0x0b}, append(bytes.Repeat([]byte{0x1c}, 6), 0x0d)...), want: [][]byte{bytes.Repeat([]byte{0x1c}, 5)}, wantEOF: true},
		{name: "too large", stream: Frame(bytes.Repeat([]byte("x"), 100)), maxSize: 50, want: nil, wantErr: ErrFrameTooLarge},
		{name: "0x1C flood over limit", stream: append([]byte{0x0b}, bytes.Repeat([]byte{0x1c}, 200)...), maxSize: 50, want: nil, wantErr: ErrFrameTooLarge},
		{name: "exactly at limit", stream: Frame(bytes.Repeat([]byte("x"), 50)), maxSize: 50, want: [][]byte{bytes.Repeat([]byte("x"), 50)}, wantEOF: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var r io.Reader = bytes.NewReader(tc.stream)
			if tc.oneByte {
				r = iotest.OneByteReader(r)
			}
			rd := NewReader(r)
			rd.MaxFrameSize = tc.maxSize
			got, err := readAll(rd)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d messages %q, want %d %q", len(got), got, len(tc.want), tc.want)
			}
			for i := range got {
				if !bytes.Equal(got[i], tc.want[i]) {
					t.Errorf("message %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
			switch {
			case tc.wantEOF && err != io.EOF:
				t.Errorf("terminal error = %v, want io.EOF", err)
			case tc.wantUEOF && !errors.Is(err, io.ErrUnexpectedEOF):
				t.Errorf("terminal error = %v, want ErrUnexpectedEOF", err)
			case tc.wantErr != nil && !errors.Is(err, tc.wantErr):
				t.Errorf("terminal error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestReaderReturnsOwnedBytes guards against aliasing the bufio buffer:
// a message must survive the next ReadMessage.
func TestReaderReturnsOwnedBytes(t *testing.T) {
	stream := append(Frame([]byte("first")), Frame([]byte("second"))...)
	rd := NewReader(bytes.NewReader(stream))
	a, _ := rd.ReadMessage()
	_, _ = rd.ReadMessage()
	if string(a) != "first" {
		t.Errorf("first message changed to %q after the next read", a)
	}
}

// TestReaderAgreesWithIngest is the shared-framing-rule check: every MLLP
// fixture must yield the same message bytes through both de-framers.
func TestReaderAgreesWithIngest(t *testing.T) {
	entries, err := filepath.Glob(filepath.Join("..", "..", "testdata", "mllp", "*.mllp"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("no mllp fixtures: %v", err)
	}
	for _, path := range entries {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			stream := mllpFixture(t, name)
			framed, _ := readAll(NewReader(bytes.NewReader(stream)))
			var viaReader [][]byte
			for _, m := range framed {
				// Ingest trims surrounding whitespace and drops empties; mirror
				// that so the comparison is about framing, not trimming.
				for _, item := range hl7.Ingest(m) {
					if len(item.Message.Source) > 0 {
						viaReader = append(viaReader, item.Message.Source)
					}
				}
			}
			var viaIngest [][]byte
			for _, item := range hl7.Ingest(stream) {
				if len(item.Message.Source) > 0 {
					viaIngest = append(viaIngest, item.Message.Source)
				}
			}
			switch name {
			case "truncated.mllp", "leading_garbage.mllp":
				// Ingest keeps a truncated frame's content and leading garbage
				// (it only strips the three framing bytes); the Reader,
				// which owns a live stream, cannot. Only assert the Reader's
				// own contract here.
				return
			}
			if len(viaReader) != len(viaIngest) {
				t.Fatalf("reader saw %d messages, ingest %d", len(viaReader), len(viaIngest))
			}
			for i := range viaReader {
				// A stream's inter-frame bytes are trimmed differently by the
				// two paths (Ingest trims the whole input once; the Reader
				// hands each frame to Ingest separately). Compare content.
				if !bytes.Equal(bytes.TrimSpace(viaReader[i]), bytes.TrimSpace(viaIngest[i])) {
					t.Errorf("message %d differs:\nreader: %q\ningest: %q", i, viaReader[i], viaIngest[i])
				}
			}
		})
	}
}

func TestReaderCorpusRoundTrip(t *testing.T) {
	for _, name := range []string{"vxu_v04.hl7", "nonstandard_delims.hl7", "crlf_endings.hl7", "batch.hl7", "truncated.hl7"} {
		t.Run(name, func(t *testing.T) {
			want := corpus(t, name)
			got, err := NewReader(bytes.NewReader(Frame(want))).ReadMessage()
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("round trip failed: err=%v equal=%v", err, bytes.Equal(got, want))
			}
		})
	}
}

// TestReaderPayloadWithFramingBytes documents the protocol limit: MLLP
// cannot carry 0x1C 0x0D inside a message, so the garbage fixture (which
// contains them) is cut at that point and the remainder, lacking a
// start-of-block, is discarded. The reader must handle it without error or panic.
func TestReaderPayloadWithFramingBytes(t *testing.T) {
	src := corpus(t, "garbage.hl7")
	got, err := readAll(NewReader(bytes.NewReader(Frame(src))))
	if err != io.EOF {
		t.Fatalf("terminal error = %v, want io.EOF", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d messages, want 1 (frame cut at the payload's own 0x1C 0x0D; the rest has no 0x0B)", len(got))
	}
	if bytes.Equal(got[0], src) {
		t.Error("payload containing framing bytes cannot round-trip intact; got it back unchanged")
	}
	if !bytes.HasPrefix(src, got[0]) {
		t.Errorf("first message %q is not a prefix of the payload", got[0])
	}
}

func FuzzReader(f *testing.F) {
	for _, name := range []string{"adt_a01.hl7", "vxu_v04.hl7", "batch.hl7", "crlf_endings.hl7", "nonstandard_delims.hl7", "garbage.hl7", "truncated.hl7"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "corpus", name))
		if err == nil {
			f.Add(Frame(b))
		}
	}
	for _, name := range []string{"single.mllp", "two_frames.mllp", "leading_garbage.mllp", "truncated.mllp", "empty_frame.mllp"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "mllp", name))
		if err == nil {
			f.Add(b)
		}
	}
	for _, p := range []string{"", "MSH", "MSH|^", "|||||", "\x0b", "\x1c\r", "\x0b\x1c", "\x0b\x0b\x1c\r"} {
		f.Add([]byte(p))
	}
	f.Fuzz(func(_ *testing.T, stream []byte) {
		rd := NewReader(bytes.NewReader(stream))
		rd.MaxFrameSize = 1 << 16
		for {
			m, err := rd.ReadMessage()
			if err != nil {
				return
			}
			_ = hl7.Parse(m) // must not panic either
		}
	})
}
