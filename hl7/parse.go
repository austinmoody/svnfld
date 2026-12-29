package hl7

import "fmt"

// headerIDs are the segments that declare a message's encoding characters.
// FHS and BHS declare them exactly as MSH does.
var headerIDs = [][]byte{[]byte("MSH"), []byte("FHS"), []byte("BHS")}

// Parse decomposes bytes into a [Message].
//
// It never fails: every input yields a message, including empty input, binary
// content, and content with no MSH segment. Anything the parser cannot make
// sense of is attached to the result as a [Diagnostic] rather than returned as
// an error — there is no error return to forget to check.
//
// Parse does not normalize. It does not strip MLLP framing, trim whitespace,
// or rewrite line endings; that is [Ingest]'s job. The message aliases src
// rather than copying it, so serializing an unmodified message returns those
// same bytes and src must not be modified afterwards.
func Parse(src []byte) *Message {
	var diagnostics []Diagnostic

	lines := scanSegmentLines(src)
	if len(lines) == 0 {
		diagnostics = append(diagnostics, Diagnostic{
			Kind:    DiagnosticEmptyInput,
			Message: "The input contains no content.",
		})
	}

	delimiters, diagnostics := detectDelimiters(src, lines, diagnostics)

	segments := make([]Segment, 0, len(lines))
	occurrences := map[string]int{}
	for _, line := range lines {
		var segment Segment
		segment, diagnostics = decomposeSegment(src, line, delimiters, occurrences, diagnostics)
		segments = append(segments, segment)
	}

	return &Message{
		Source:      src,
		Delimiters:  delimiters,
		Segments:    segments,
		Diagnostics: diagnostics,
	}
}

// scanSegmentLines splits src into segment spans on CR, LF, or CRLF, skipping
// lines that are empty or only spaces and tabs. Spans exclude the terminators,
// so the original line endings survive untouched in the source and the
// round-trip stays byte-identical whichever style the input used.
//
// The scan walks bytes directly. A bufio.Scanner would normalize terminators
// and impose a token limit, and splitting decoded text would produce offsets
// into a derived string rather than into the source.
func scanSegmentLines(src []byte) []Span {
	var spans []Span
	appendLine := func(span Span) {
		if span.IsEmpty() {
			return
		}
		for i := span.Start; i < span.End; i++ {
			if src[i] != ' ' && src[i] != '\t' {
				spans = append(spans, span)
				return
			}
		}
	}

	lineStart := 0
	for i := 0; i < len(src); {
		b := src[i]
		if b != '\r' && b != '\n' {
			i++
			continue
		}
		appendLine(Span{Start: lineStart, End: i})
		if b == '\r' && i+1 < len(src) && src[i+1] == '\n' {
			i += 2
		} else {
			i++
		}
		lineStart = i
	}
	appendLine(Span{Start: lineStart, End: len(src)})
	return spans
}

// detectDelimiters reads MSH-1 (the byte just after the identifier) and MSH-2
// (the bytes up to the next field separator) from the first header segment.
// FHS and BHS declare delimiters the same way and are used when they come
// first. The missing-header diagnostic is raised when there is no MSH at all,
// and also when the first segment is not a header — the later MSH still
// supplies the delimiters, but the content preceding it is not a well-formed
// message.
func detectDelimiters(src []byte, lines []Span, diagnostics []Diagnostic) (Delimiters, []Diagnostic) {
	var header Span
	found, sawMSH := false, false
	for _, line := range lines {
		if line.Len() < 3 {
			continue
		}
		id := src[line.Start : line.Start+3]
		if !isHeaderID(id) {
			continue
		}
		if !found {
			header, found = line, true
		}
		if string(id) == "MSH" {
			header, found, sawMSH = line, true, true
			break
		}
	}

	if !sawMSH && len(lines) > 0 {
		diagnostics = append(diagnostics, Diagnostic{
			Kind:    DiagnosticMissingHeaderSegment,
			Message: `No MSH segment found; default encoding characters (|^~\&) were assumed.`,
		})
	}
	if !found {
		return StandardDelimiters(), diagnostics
	}
	first := lines[0]
	if sawMSH && (first.Len() < 3 || !isHeaderID(src[first.Start:first.Start+3])) {
		span := lines[0]
		diagnostics = append(diagnostics, Diagnostic{
			Kind: DiagnosticMissingHeaderSegment,
			Message: "The first segment is not a header; content before MSH was decomposed " +
				"with the encoding characters MSH declared later.",
			Span: &span,
		})
	}
	if header.Len() < 4 {
		span := header
		diagnostics = append(diagnostics, Diagnostic{
			Kind:    DiagnosticIncompleteEncodingCharacters,
			Message: "The header segment ends before declaring a field separator; defaults were assumed.",
			Span:    &span,
		})
		return StandardDelimiters(), diagnostics
	}

	delimiters := Delimiters{Field: src[header.Start+3]}
	encodingStart := header.Start + 4
	i := encodingStart
	for i < header.End && src[i] != delimiters.Field {
		i++
	}
	encoding := src[encodingStart:i]
	// A fifth character — the 2.7 truncation character — is tolerated and
	// ignored; nothing below subcomponent is decomposed.
	if len(encoding) > 0 {
		delimiters.Component = Declared(encoding[0])
	}
	if len(encoding) > 1 {
		delimiters.Repetition = Declared(encoding[1])
	}
	if len(encoding) > 2 {
		delimiters.Escape = Declared(encoding[2])
	}
	if len(encoding) > 3 {
		delimiters.Subcomponent = Declared(encoding[3])
	}
	if len(encoding) < 4 {
		span := Span{Start: encodingStart, End: i}
		plural := "s"
		if len(encoding) == 1 {
			plural = ""
		}
		diagnostics = append(diagnostics, Diagnostic{
			Kind: DiagnosticIncompleteEncodingCharacters,
			Message: fmt.Sprintf(
				"MSH-2 declares only %d encoding character%s; undeclared levels are not decomposed.",
				len(encoding), plural,
			),
			Span: &span,
		})
	}
	return delimiters, diagnostics
}

// isHeaderID reports whether a three-byte identifier declares delimiters.
func isHeaderID(id []byte) bool {
	for _, header := range headerIDs {
		if string(id) == string(header) {
			return true
		}
	}
	return false
}

// decomposeSegment splits one line into fields, numbering them by HL7 rules
// and noting the anomalies the line itself reveals.
func decomposeSegment(
	src []byte,
	line Span,
	delimiters Delimiters,
	occurrences map[string]int,
	diagnostics []Diagnostic,
) (Segment, []Diagnostic) {
	tokens := split(src, line, delimiters.Field)
	idSpan := tokens[0]
	id := string(src[idSpan.Start:idSpan.End])

	conventionalID := isConventionalID(src[idSpan.Start:idSpan.End])
	if !conventionalID {
		span := idSpan
		shown := id
		if len(shown) > 20 {
			shown = shown[:20]
		}
		diagnostics = append(diagnostics, Diagnostic{
			Kind:    DiagnosticUnusualSegmentIdentifier,
			Message: fmt.Sprintf("Segment identifier %q is not the conventional three alphanumeric characters.", shown),
			Span:    &span,
		})
	}
	if len(tokens) == 1 && conventionalID {
		span := line
		diagnostics = append(diagnostics, Diagnostic{
			Kind:    DiagnosticTruncatedSegment,
			Message: fmt.Sprintf("Segment %s has no fields.", id),
			Span:    &span,
		})
	}

	occurrences[id]++
	segment := Segment{
		Span:       line,
		ID:         idSpan,
		Occurrence: occurrences[id],
	}

	if isHeaderID(src[idSpan.Start:idSpan.End]) && len(tokens) > 1 {
		// MSH-1 is the field separator character itself and MSH-2 is the
		// encoding characters. Neither is decomposed — their values are the
		// delimiters — so splitting on the field separator puts field 3 at
		// token 2, and every later token at its index plus three.
		segment.Fields = make([]Field, 0, len(tokens))
		segment.Fields = append(segment.Fields,
			Field{Span: Span{Start: idSpan.End, End: idSpan.End + 1}, Number: 1},
			Field{Span: tokens[1], Number: 2},
		)
		for i, token := range tokens[2:] {
			segment.Fields = append(segment.Fields, decomposeField(src, token, i+3, delimiters))
		}
		return segment, diagnostics
	}

	segment.Fields = make([]Field, 0, len(tokens)-1)
	for i, token := range tokens[1:] {
		segment.Fields = append(segment.Fields, decomposeField(src, token, i+1, delimiters))
	}
	return segment, diagnostics
}

// isConventionalID reports whether an identifier is the conventional three
// alphanumeric characters.
func isConventionalID(id []byte) bool {
	if len(id) != 3 {
		return false
	}
	for _, b := range id {
		alphanumeric := (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
		if !alphanumeric {
			return false
		}
	}
	return true
}

// decomposeField splits a field span all the way down. Every level below the
// field is decomposed even when its delimiter never appears, so a plain value
// still presents one repetition holding one component holding one
// subcomponent. A level whose delimiter the message never declared yields
// exactly one child, which is the same shape as "the delimiter did not
// appear" — and means the same thing.
func decomposeField(src []byte, span Span, number int, delimiters Delimiters) Field {
	field := Field{Span: span, Number: number}
	reps := splitOptional(src, span, delimiters.Repetition)
	field.Repetitions = make([]Repetition, 0, len(reps))
	for _, repSpan := range reps {
		repetition := Repetition{Span: repSpan}
		comps := splitOptional(src, repSpan, delimiters.Component)
		repetition.Components = make([]Component, 0, len(comps))
		for _, compSpan := range comps {
			component := Component{Span: compSpan}
			subs := splitOptional(src, compSpan, delimiters.Subcomponent)
			component.Subcomponents = make([]Subcomponent, 0, len(subs))
			for _, subSpan := range subs {
				component.Subcomponents = append(component.Subcomponents, Subcomponent{Span: subSpan})
			}
			repetition.Components = append(repetition.Components, component)
		}
		field.Repetitions = append(field.Repetitions, repetition)
	}
	return field
}

// splitOptional splits on a delimiter the message may not have declared. An
// undeclared delimiter leaves the span whole.
func splitOptional(src []byte, span Span, delimiter OptionalByte) []Span {
	if !delimiter.Present {
		return []Span{span}
	}
	return split(src, span, delimiter.Byte)
}

// split divides a span on a delimiter byte. It always returns at least one
// span, and trailing delimiters produce trailing empty spans rather than being
// dropped, because an empty trailing element is content the source contained.
// The delimiter is counted first so the result is allocated once at its exact
// length (D5), which keeps a flood of delimiters from growing the slice.
func split(src []byte, span Span, delimiter byte) []Span {
	count := 1
	for i := span.Start; i < span.End; i++ {
		if src[i] == delimiter {
			count++
		}
	}
	spans := make([]Span, 0, count)
	tokenStart := span.Start
	for i := span.Start; i < span.End; i++ {
		if src[i] == delimiter {
			spans = append(spans, Span{Start: tokenStart, End: i})
			tokenStart = i + 1
		}
	}
	return append(spans, Span{Start: tokenStart, End: span.End})
}
