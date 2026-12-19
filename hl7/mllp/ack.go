package mllp

import (
	"strconv"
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
// MSA segment, terminated by CR, using the received message's own field
// separator and encoding characters so the sender can read it with the
// delimiters it chose. Sender and receiver (MSH-3..6) are swapped, MSH-9 is
// ACK with the received trigger event, MSH-11 echoes the received processing
// ID (P when absent), MSH-12 echoes the received version,
// MSA-1 carries the code, MSA-2 the received control ID, and MSA-3 the text,
// escaped so delimiters in it cannot alter the segment.
//
// A received message with no header, or one that declared fewer than four
// encoding characters, is acknowledged with the standard |^~\& set; there is
// nothing sensible to echo, and the sender already has a diagnostic.
func BuildACK(received *hl7.Message, code Code, text string) []byte {
	d := hl7.StandardDelimiters()
	if received != nil && received.Segment("MSH") != nil && complete(received.Delimiters) {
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
		msgType += string(d.Component.Byte) + d.Encode(event)
	}
	msh := []string{
		"MSH" + fs + enc,
		d.Encode(recvApp), d.Encode(recvFac), // we are the receiver; now we send
		d.Encode(sendApp), d.Encode(sendFac),
		Clock().UTC().Format("20060102150405"),
		"",
		msgType,
		d.Encode(ControlID()),
		d.Encode(processing),
		d.Encode(version),
	}
	msa := []string{"MSA", string(code), d.Encode(control), d.Encode(text)}

	out := make([]byte, 0, 128)
	out = appendJoined(out, msh, d.Field)
	out = append(out, '\r')
	out = appendJoined(out, msa, d.Field)
	return append(out, '\r')
}

// complete reports whether all four encoding characters were declared.
func complete(d hl7.Delimiters) bool {
	return d.Component.Present && d.Repetition.Present && d.Escape.Present && d.Subcomponent.Present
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
