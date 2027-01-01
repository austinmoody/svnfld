// Package hl7 parses HL7 version 2 messages into a lossless, span-based
// structure.
//
// A [Message] holds the original input bytes unmodified plus a tree of nodes
// — segments, fields, repetitions, components, and subcomponents — that carry
// only byte ranges ([Span]) into those bytes. No node stores text, so
// serializing an unmodified message returns its input exactly, and asking
// which element sits at a given byte offset is a comparison rather than a
// search.
//
// [Parse] never fails. Every input — empty, binary, missing MSH — yields a
// message; structural anomalies attach as [Diagnostic] values instead of
// being returned as errors. Values are materialized on demand: [Message.Raw]
// returns bytes verbatim and [Message.Value] returns escape-decoded text,
// both against the delimiters the message itself declared.
//
// [Ingest] handles what arrives before parsing: MLLP framing, surrounding
// whitespace, batch envelopes, and multi-message content. Intake may
// normalize; Parse may not.
//
// Paths name elements by position — "PID-5.1", "OBX[2]-3", "PID-3(*).1" —
// with 1-based segment occurrences in brackets and field repetitions in
// parentheses, either of which may be "*" for every one. An index left off
// means the first, so "OBX-3" is the first OBX. [ParsePath] reads the
// grammar, [Message.Resolve] returns the matching spans, and [Match.Path]
// and [Message.PathOf] render a position canonically, omitting levels the
// message never split.
//
// Editing is splicing. An [Edit] names a span and its replacement bytes;
// [Message.Apply] copies the source with the edits substituted and nothing
// else touched, and [Message.Commit] parses that result into a new message.
// Messages are never mutated, so spans from the old message do not apply to
// the new one — resolve paths again. [Message.SetValue] builds an edit from
// decoded text, escaping delimiters so a value cannot change structure; a raw
// Edit is the escape hatch for structural changes such as deleting a segment.
//
// [Diff] and [DiffAt] compare two messages and report every difference as a
// path-addressed [Change] — value changes, added or removed nodes, and moved
// segments — comparing values escape-decoded and never mutating either
// message, so the lossless invariant holds across a comparison too.
//
// The package depends only on the Go standard library.
package hl7
