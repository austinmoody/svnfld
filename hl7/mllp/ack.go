package mllp

import (
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/austinmoody/svnfld/hl7"
)

// Code is an acknowledgement code as carried in MSA-1.
type Code string

// The acknowledgement codes of HL7 table 0008: original-mode application
// (A*) and enhanced-mode commit (C*) accept, error, and reject.
const (
	AA Code = "AA"
	AE Code = "AE"
	AR Code = "AR"
	CA Code = "CA"
	CE Code = "CE"
	CR Code = "CR"
)

// Class groups acknowledgement codes by what a sender should do about them.
type Class int

const (
	// Malformed means the reply carried no recognizable MSA-1 — no MSA
	// segment, an empty code, or one outside table 0008.
	Malformed Class = iota
	// Accepted is AA or CA.
	Accepted
	// Errored is AE or CE: the receiver could not process the message.
	Errored
	// Rejected is AR or CR: the receiver refused the message.
	Rejected
)

// String names the class.
func (c Class) String() string {
	switch c {
	case Accepted:
		return "accepted"
	case Errored:
		return "errored"
	case Rejected:
		return "rejected"
	default:
		return "malformed"
	}
}

// Result is what [Classify] read from an acknowledgement.
type Result struct {
	// Code is MSA-1 as received, including an unrecognized or empty value.
	Code Code
	// Class is the code's classification.
	Class Class
	// ControlID is MSA-2, the control ID of the message being acknowledged.
	ControlID string
	// Text is the decoded MSA-3, the receiver's free-text explanation.
	Text string
}

// Classify reads an acknowledgement's MSA segment. It never fails: a message
// with no MSA, or one that is not HL7 at all, classifies as [Malformed].
// Codes are matched case-sensitively, as the standard defines them.
func Classify(ack *hl7.Message) Result {
	if ack == nil {
		return Result{}
	}
	r := Result{
		Code:      Code(value(ack, "MSA-1")),
		ControlID: value(ack, "MSA-2"),
		Text:      value(ack, "MSA-3"),
	}
	switch r.Code {
	case AA, CA:
		r.Class = Accepted
	case AE, CE:
		r.Class = Errored
	case AR, CR:
		r.Class = Rejected
	default:
		r.Class = Malformed
	}
	return r
}

// value returns the decoded text of the first match of a path, or "".
func value(m *hl7.Message, path string) string {
	p, err := hl7.ParsePath(path)
	if err != nil {
		return ""
	}
	matches := m.Resolve(p)
	if len(matches) == 0 {
		return ""
	}
	return m.Value(matches[0].Span)
}

// Clock supplies the time stamped into MSH-7 of a built acknowledgement.
// Tests replace it for deterministic output.
var Clock = time.Now

// ackSequence makes control IDs unique within a process.
var ackSequence atomic.Uint64

// ControlID supplies MSH-10 for a built acknowledgement. The default is
// "svnfld-<unix nanoseconds>-<sequence>"; tests replace it.
var ControlID = func() string {
	n := ackSequence.Add(1)
	return "svnfld-" + strconv.FormatInt(Clock().UnixNano(), 10) + "-" + strconv.FormatUint(n, 10)
}

// BuildACK builds the acknowledgement for a received message: an MSH and an
// MSA segment, terminated by CR. When the received delimiters are safe to
// echo — all five distinct, printable ASCII characters that are not letters,
// digits, or spaces — the ACK uses them, so the sender can read it with the
// delimiters it chose; in every other case it uses the standard |^~\& set.
// Either way the ACK's own MSH-1 and MSH-2 declare the set in use, so a
// conforming reader copes. Sender and receiver (MSH-3..6) are swapped, MSH-9
// is ACK with the received trigger event, MSH-11 echoes the received
// processing ID (P when absent), MSH-12 echoes the received version, MSA-1
// carries the code, MSA-2 the received control ID, and MSA-3 the text.
//
// Every echoed value, the code, and the text are escaped so that delimiters
// cannot alter the segment and CR, LF, 0x0B, and 0x1C are written as hex
// escapes, so the result is always exactly two CR-terminated segments in one
// frame whatever the received message held, and each value still decodes to
// what was received.
//
// A received message with no header is acknowledged with the standard set;
// there is nothing sensible to echo, and the sender already has a diagnostic.
func BuildACK(received *hl7.Message, code Code, text string) []byte {
	d := hl7.StandardDelimiters()
	if received != nil && received.Segment("MSH") != nil && safeDelimiters(received.Delimiters) {
		d = received.Delimiters
	}
	var (
		sendApp, sendFac, recvApp, recvFac, event, control, processing, version string
	)
	if received != nil {
		sendApp = value(received, "MSH-3")
		sendFac = value(received, "MSH-4")
		recvApp = value(received, "MSH-5")
		recvFac = value(received, "MSH-6")
		event = value(received, "MSH-9.2")
		control = value(received, "MSH-10")
		processing = value(received, "MSH-11")
		version = value(received, "MSH-12")
	}
	if processing == "" {
		processing = "P"
	}

	fs := string(d.Field)
	enc := string([]byte{d.Component.Byte, d.Repetition.Byte, d.Escape.Byte, d.Subcomponent.Byte})
	msgType := "ACK"
	if event != "" {
		msgType += string(d.Component.Byte) + encodeACK(d, event)
	}
	msh := []string{
		"MSH" + fs + enc,
		encodeACK(d, recvApp), encodeACK(d, recvFac), // we are the receiver; now we send
		encodeACK(d, sendApp), encodeACK(d, sendFac),
		Clock().UTC().Format("20060102150405"),
		"",
		msgType,
		encodeACK(d, ControlID()),
		encodeACK(d, processing),
		encodeACK(d, version),
	}
	msa := []string{"MSA", encodeACK(d, string(code)), encodeACK(d, control), encodeACK(d, text)}

	out := make([]byte, 0, 128)
	out = appendJoined(out, msh, d.Field)
	out = append(out, '\r')
	out = appendJoined(out, msa, d.Field)
	return append(out, '\r')
}

// encodeACK encodes text for the acknowledgement: d.Encode first, then CR,
// LF, 0x0B, and 0x1C as hex escapes, so echoed content can neither add a
// field nor end a segment or a frame. The order matters: encoding first means
// the replacement pass never meets an escape character it inserts, because
// the delimiters in play never are one of the four structural bytes.
func encodeACK(d hl7.Delimiters, text string) string {
	s := d.Encode(text)
	if !strings.ContainsAny(s, "\r\n\x0b\x1c") {
		return s
	}
	const hexDigits = "0123456789ABCDEF"
	esc := d.Escape.Byte
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch b := s[i]; b {
		case '\r', '\n', 0x0B, 0x1C:
			out = append(out, esc, 'X', hexDigits[b>>4], hexDigits[b&0x0F], esc)
		default:
			out = append(out, b)
		}
	}
	return string(out)
}

// safeDelimiters reports whether the received delimiters can be echoed in an
// acknowledgement: all four encoding characters declared, all five distinct,
// and each a printable ASCII character (0x21–0x7E) that is not a letter or a
// digit, so no delimiter collides with a control byte or with the characters
// an escape sequence is made of.
func safeDelimiters(d hl7.Delimiters) bool {
	if !d.Component.Present || !d.Repetition.Present || !d.Escape.Present || !d.Subcomponent.Present {
		return false
	}
	if !safeDelimiterByte(d.Field) {
		return false
	}
	var seen [256]bool
	seen[d.Field] = true
	for _, ob := range []hl7.OptionalByte{d.Component, d.Repetition, d.Escape, d.Subcomponent} {
		if !safeDelimiterByte(ob.Byte) || seen[ob.Byte] {
			return false
		}
		seen[ob.Byte] = true
	}
	return true
}

// safeDelimiterByte reports whether b can serve as an echoed delimiter: a
// printable ASCII character that is not a letter, digit, or space.
func safeDelimiterByte(b byte) bool {
	if b < 0x21 || b > 0x7E {
		return false
	}
	switch {
	case b >= '0' && b <= '9', b >= 'A' && b <= 'Z', b >= 'a' && b <= 'z':
		return false
	}
	return true
}

func appendJoined(out []byte, fields []string, sep byte) []byte {
	for i, f := range fields {
		if i > 0 {
			out = append(out, sep)
		}
		out = append(out, f...)
	}
	return out
}
