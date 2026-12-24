package mllp

import (
	"bufio"
	"fmt"
	"io"
)

// The MLLP framing bytes.
const (
	startBlock = 0x0B
	endBlock   = 0x1C
	endData    = 0x0D
)

// DefaultMaxFrameSize bounds a frame when a [Reader] or [Listener] does not
// set its own limit. Real messages are kilobytes; anything approaching this
// is a peer that never sends end-of-block.
const DefaultMaxFrameSize = 16 << 20

// Frame wraps message bytes in MLLP framing: 0x0B, the bytes verbatim, then
// 0x1C 0x0D. It accepts any bytes, including none, and changes nothing inside
// them — line endings and trailing terminators go on the wire as given.
func Frame(msg []byte) []byte {
	out := make([]byte, 0, len(msg)+3)
	out = append(out, startBlock)
	out = append(out, msg...)
	return append(out, endBlock, endData)
}

// Reader de-frames an MLLP byte stream one message at a time. It assumes
// nothing about where reads split: a frame may arrive a byte at a time or
// several frames may arrive at once.
type Reader struct {
	// MaxFrameSize caps the bytes accumulated for one frame; zero means
	// [DefaultMaxFrameSize]. Exceeding it yields [ErrFrameTooLarge].
	MaxFrameSize int

	r *bufio.Reader
}

// NewReader returns a Reader over r.
func NewReader(r io.Reader) *Reader {
	return &Reader{r: bufio.NewReader(r)}
}

// ReadMessage returns the bytes of the next frame, exclusive of the framing
// bytes, in a freshly allocated slice. Bytes before a start-of-block are
// discarded. A stream that ends cleanly between frames yields [io.EOF]; one
// that ends inside a frame yields an error wrapping [io.ErrUnexpectedEOF],
// and no partial message. Any other read error is returned as is.
func (rd *Reader) ReadMessage() ([]byte, error) {
	limit := rd.MaxFrameSize
	if limit <= 0 {
		limit = DefaultMaxFrameSize
	}

	// Discard until start-of-block.
	for {
		b, err := rd.r.ReadByte()
		if err != nil {
			return nil, err // io.EOF here is a clean end between frames
		}
		if b == startBlock {
			break
		}
	}

	var (
		msg    []byte
		sawEnd bool // the previous byte was end-of-block
	)
	for {
		b, err := rd.r.ReadByte()
		if err != nil {
			if err == io.EOF {
				return nil, fmt.Errorf("mllp: stream ended inside a frame after %d bytes: %w", len(msg), io.ErrUnexpectedEOF)
			}
			return nil, err
		}
		if sawEnd {
			if b == endData {
				return msg, nil
			}
			// A lone 0x1C is data; keep it and continue.
			msg = append(msg, endBlock)
			sawEnd = false
			if len(msg) > limit {
				return nil, ErrFrameTooLarge
			}
		}
		if b == endBlock {
			sawEnd = true
			continue
		}
		msg = append(msg, b)
		if len(msg) > limit {
			return nil, ErrFrameTooLarge
		}
	}
}
