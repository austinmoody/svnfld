// Package mllp moves HL7v2 messages over the Minimal Lower Layer Protocol:
// a start-of-block byte (0x0B), the message bytes, and an end-of-block pair
// (0x1C 0x0D) on a TCP connection, optionally under TLS.
//
// [Frame] and [Reader] implement the framing. [Dial] opens a connection on
// which [Conn.Send] delivers one message and returns its acknowledgement;
// [Listen] accepts connections and hands every received message to a
// [Handler]. [BuildACK] and [Classify] cover the acknowledgement vocabulary
// both sides share.
//
// The framing bytes are the same three [hl7.Ingest] strips from pasted or
// piped input, and [hl7.Ingest] keeps a line boundary where it removes an
// end-of-block, so the two agree on the messages a well-formed stream holds
// and are cross-tested. They differ outside frames: [Reader] discards bytes
// before a start-of-block and yields nothing for a truncated frame, while
// [hl7.Ingest], on a finished buffer, keeps both.
//
// Message bytes are carried verbatim: the transport never re-serializes a
// message from its tree, so what a peer receives is exactly what
// [hl7.Message.Serialize] returned. The package depends only on the standard
// library.
package mllp
