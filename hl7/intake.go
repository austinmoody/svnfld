package hl7

import "bytes"

// ItemKind distinguishes what an intake item holds.
type ItemKind string

const (
	// ItemMessage is a message: a run of lines beginning with MSH, or content
	// that arrived outside any envelope.
	ItemMessage ItemKind = "message"
	// ItemEnvelope is a run of batch or file envelope segments — FHS, BHS,
	// BTS, FTS — which describe the transfer rather than a patient.
	ItemEnvelope ItemKind = "envelope"
)

// Item is one unit of content [Ingest] found: a parsed message plus what kind
// of content it turned out to be.
type Item struct {
	// Kind says whether this item is a message or a batch envelope.
	Kind ItemKind
	// Message is the parsed content. Its source is a verbatim slice of the
	// normalized input, so it serializes back to exactly the bytes intake
	// handed the parser.
	Message *Message
}

// envelopeIDs are the batch and file envelope segments.
var envelopeIDs = [][]byte{[]byte("FHS"), []byte("BHS"), []byte("BTS"), []byte("FTS")}

// mshID starts a message.
var mshID = []byte("MSH")

// Ingest turns whatever arrived — pasted, piped, opened, or read off a socket
// — into individually parseable items.
//
// It normalizes first, removing MLLP framing bytes — leaving a line
// terminator in place of a removed end-of-block when none is already there,
// so two frames never merge into one line — and trimming whitespace around
// the whole
// input, then splits the result at each MSH segment and at each transition
// into or out of a batch envelope. Normalization stops there: within an item
// the bytes are a verbatim slice of the normalized input, line endings
// included, so every item round-trips byte-identically through [Parse].
//
// Ingest always returns at least one item, so callers never have to tell
// "nothing to show" apart from an error. Empty input yields a single item
// whose message carries the empty-input diagnostic.
func Ingest(src []byte) []Item {
	normalized := normalize(src)
	if len(normalized) == 0 {
		return []Item{{Kind: ItemMessage, Message: Parse(normalized)}}
	}

	chunks := splitItems(normalized)
	items := make([]Item, 0, len(chunks))
	for _, chunk := range chunks {
		items = append(items, Item{
			Kind:    chunk.kind,
			Message: Parse(normalized[chunk.span.Start:chunk.span.End]),
		})
	}
	return items
}

// normalize strips MLLP framing — the start-of-block byte 0x0B and the
// end-of-block pair 0x1C 0x0D — and trims whitespace around the whole input.
// Where an end-of-block is removed between two runs of content it leaves a
// line boundary, so the message before it and the content after it never
// share a line. A start-of-block is only dropped. Nothing else is touched:
// line endings inside the content are the content.
//
// The boundary is one line terminator, written just before the next kept
// byte, and only when none is there already: nothing is added when the
// output so far is empty or ends with a line terminator, when the next kept
// byte is itself a line terminator, or when no content follows. It is '\r',
// except directly after a 0x1C, where normalize writes '\n' so that it never
// itself completes an end-of-block pair. It is the only byte normalize ever
// adds, at most one per removed pair, so the output never outgrows the
// len(src) buffer it is allocated with.
//
// When neither framing byte is present the result is a slice of src rather
// than a copy, so the common case allocates nothing.
func normalize(src []byte) []byte {
	if framed(src) {
		out := make([]byte, 0, len(src))
		// boundary is set when an end-of-block has been removed after
		// content that did not end its own line.
		boundary := false
		for i := 0; i < len(src); i++ {
			b := src[i]
			switch {
			case b == 0x0B:
				continue
			case b == 0x1C && i+1 < len(src) && src[i+1] == 0x0D:
				if n := len(out); n > 0 && !isLineTerminator(out[n-1]) {
					boundary = true
				}
				i++
				continue
			}
			if boundary {
				boundary = false
				switch {
				case isLineTerminator(b):
					// The input supplies the boundary.
				case out[len(out)-1] == 0x1C:
					out = append(out, '\n')
				default:
					out = append(out, '\r')
				}
			}
			out = append(out, b)
		}
		src = out
	}
	return bytes.Trim(src, " \t\r\n")
}

// isLineTerminator reports whether b ends a line.
func isLineTerminator(b byte) bool {
	return b == '\r' || b == '\n'
}

// framed reports whether src carries MLLP framing bytes that normalization
// has to remove, which is what lets the unframed case avoid a copy.
func framed(src []byte) bool {
	if bytes.IndexByte(src, 0x0B) >= 0 {
		return true
	}
	return bytes.Contains(src, []byte{0x1C, 0x0D})
}

// chunk is a run of consecutive lines that becomes one item. Its span runs
// from the first byte of its first line to the end of its last line's
// terminator, so consecutive chunks tile the normalized input exactly.
type chunk struct {
	kind ItemKind
	span Span
}

// splitItems divides the normalized input into chunks, starting a new one at
// every MSH segment and at every transition into or out of an envelope. Lines
// that are neither — content before a header, garbage, blank lines — join the
// chunk in progress rather than being dropped.
func splitItems(src []byte) []chunk {
	var chunks []chunk
	appendLine := func(kind ItemKind, line Span, boundary bool) {
		if boundary || len(chunks) == 0 {
			chunks = append(chunks, chunk{kind: kind, span: line})
			return
		}
		chunks[len(chunks)-1].span.End = line.End
	}

	lineStart := 0
	for lineStart < len(src) {
		contentEnd, lineEnd := lineExtent(src, lineStart)
		content := src[lineStart:contentEnd]
		line := Span{Start: lineStart, End: lineEnd}

		switch {
		case isBlank(content):
			// Blank lines belong to whatever they follow; they are never a
			// boundary of their own.
			appendLine(ItemMessage, line, false)
		case hasSegmentID(content, mshID):
			appendLine(ItemMessage, line, true)
		case isEnvelopeLine(content):
			appendLine(ItemEnvelope, line, currentKind(chunks) != ItemEnvelope)
		default:
			appendLine(ItemMessage, line, currentKind(chunks) == ItemEnvelope)
		}
		lineStart = lineEnd
	}
	return chunks
}

// currentKind reports the kind of the chunk in progress, or the empty kind
// when there is none.
func currentKind(chunks []chunk) ItemKind {
	if len(chunks) == 0 {
		return ""
	}
	return chunks[len(chunks)-1].kind
}

// lineExtent finds where the line beginning at start ends: contentEnd
// excludes the terminator, lineEnd includes it.
func lineExtent(src []byte, start int) (contentEnd, lineEnd int) {
	i := start
	for i < len(src) && src[i] != '\r' && src[i] != '\n' {
		i++
	}
	contentEnd = i
	if i < len(src) {
		if src[i] == '\r' && i+1 < len(src) && src[i+1] == '\n' {
			return contentEnd, i + 2
		}
		return contentEnd, i + 1
	}
	return contentEnd, i
}

// isBlank reports whether a line holds nothing but spaces and tabs.
func isBlank(content []byte) bool {
	for _, b := range content {
		if b != ' ' && b != '\t' {
			return false
		}
	}
	return true
}

// isEnvelopeLine reports whether a line begins with a batch or file envelope
// segment.
func isEnvelopeLine(content []byte) bool {
	for _, id := range envelopeIDs {
		if hasSegmentID(content, id) {
			return true
		}
	}
	return false
}

// hasSegmentID reports whether a line begins with the given segment
// identifier. The identifier must be followed by a non-alphanumeric byte or
// the end of the line, so a Z-segment named MSHX is not mistaken for a
// message boundary.
func hasSegmentID(content, id []byte) bool {
	if !bytes.HasPrefix(content, id) {
		return false
	}
	if len(content) == len(id) {
		return true
	}
	next := content[len(id)]
	alphanumeric := (next >= '0' && next <= '9') ||
		(next >= 'A' && next <= 'Z') ||
		(next >= 'a' && next <= 'z')
	return !alphanumeric
}
