package hl7

import "fmt"

// DiagnosticKind identifies a structural anomaly. It is a defined string type
// so callers can switch on it and so later versions can add kinds without
// breaking that switch.
type DiagnosticKind string

// The anomalies parsing reports. Each is attached to the message it was found
// in; none of them stops a parse.
const (
	// DiagnosticEmptyInput means the input held no content at all — it was
	// empty or only whitespace and line endings.
	DiagnosticEmptyInput DiagnosticKind = "emptyInput"
	// DiagnosticMissingHeaderSegment means the message does not begin with a
	// header segment: either no MSH was found at all, so the conventional
	// encoding characters were assumed, or content precedes the MSH.
	DiagnosticMissingHeaderSegment DiagnosticKind = "missingHeaderSegment"
	// DiagnosticIncompleteEncodingCharacters means the header segment declared
	// fewer than the four conventional encoding characters in MSH-2, so the
	// undeclared levels are not decomposed.
	DiagnosticIncompleteEncodingCharacters DiagnosticKind = "incompleteEncodingCharacters"
	// DiagnosticUnusualSegmentIdentifier means a segment identifier is not the
	// conventional three alphanumeric characters.
	DiagnosticUnusualSegmentIdentifier DiagnosticKind = "unusualSegmentIdentifier"
	// DiagnosticTruncatedSegment means a segment consists of its identifier
	// alone, with no field separator after it.
	DiagnosticTruncatedSegment DiagnosticKind = "truncatedSegment"
	// DiagnosticUnknownVersion means the HL7 version the message declares in
	// MSH-12 is missing, empty, or not one the dictionary package ships, so
	// spec lookups fell back to a default version. It is attached by the
	// spec package's version detection rather than by parsing, since parsing
	// does not interpret field values.
	DiagnosticUnknownVersion DiagnosticKind = "unknownVersion"
)

// Diagnostic describes something the parser noticed but could not treat as an
// error, because parsing has no error path. Diagnostics are attached to the
// message; they explain what could not be understood without refusing the
// input that contained it.
type Diagnostic struct {
	// Kind identifies the anomaly.
	Kind DiagnosticKind
	// Message is a human-readable explanation.
	Message string
	// Span locates the anomaly in the source, and is nil for anomalies with
	// no location, such as empty input.
	Span *Span
}

// String renders the diagnostic for logs and test failures, including its
// span when it has one.
func (d Diagnostic) String() string {
	if d.Span != nil {
		return fmt.Sprintf("%s [%d,%d): %s", d.Kind, d.Span.Start, d.Span.End, d.Message)
	}
	return fmt.Sprintf("%s: %s", d.Kind, d.Message)
}
