package hl7

import (
	"fmt"
	"strconv"
	"strings"
)

// All is the wildcard index for [Path.SegmentOccurrence] and
// [Path.Repetition]: every occurrence of the segment, or every repetition of
// the field. It is written "*" in path strings, as in "OBX[*]-3.1" and
// "PID-3(*).1". No other level accepts it.
const All = -1

// Path addresses an element of a message by position: a segment, optionally
// one of its fields, and optionally a component and subcomponent within that
// field. It is the textual vocabulary shared by the CLI query, the TUI, and
// hit-testing, with the grammar
//
//	SEG                  PID
//	SEG[N]-F             OBX[2]-3          segment occurrence, 1-based
//	SEG[*]-F             OBX[*]-3          every occurrence
//	SEG-F                PID-5
//	SEG-F(R)             PID-3(2)          field repetition, 1-based
//	SEG-F(*)             PID-3(*)          every repetition
//	SEG-F.C              PID-5.1
//	SEG-F.C.S            PID-3.4.2
//
// A zero index means the level is not addressed: Field 0 is the whole
// segment, Component 0 the whole field (or repetition), Subcomponent 0 the
// whole component. A zero SegmentOccurrence or Repetition means the first,
// so "OBX-3" is the first OBX and "PID-3.1" is component 1 of the first
// repetition; write [All] to address every one.
//
// Paths compare with ==, so they can be map keys and test expectations.
type Path struct {
	// Segment is the segment identifier exactly as it appears in the
	// message, compared byte for byte.
	Segment string
	// SegmentOccurrence is the 1-based occurrence among segments sharing the
	// identifier, 0 for the first, or [All].
	SegmentOccurrence int
	// Field is the HL7 field number, or 0 to address the whole segment.
	Field int
	// Repetition is the 1-based repetition within the field, 0 for the
	// first, or [All].
	Repetition int
	// Component is the 1-based component within the repetition, or 0.
	Component int
	// Subcomponent is the 1-based subcomponent within the component, or 0.
	Subcomponent int
}

// String renders the path exactly as written: every non-zero level appears,
// with [All] as "*". For any path [ParsePath] produced, or [Message.Resolve]
// accepts, the result is in the grammar ParsePath accepts; a hand-built path
// with a negative index other than [All], an empty Segment, or an identifier
// containing grammar bytes renders a string that does not parse back. It
// applies no collapse rules, because it has no message to consult; see
// [Match.Path] and [Message.PathOf] for canonical rendering against a
// message.
func (p Path) String() string {
	var b strings.Builder
	b.WriteString(p.Segment)
	if p.SegmentOccurrence != 0 {
		b.WriteByte('[')
		b.WriteString(index(p.SegmentOccurrence))
		b.WriteByte(']')
	}
	if p.Field == 0 {
		return b.String()
	}
	b.WriteByte('-')
	b.WriteString(strconv.Itoa(p.Field))
	if p.Repetition != 0 {
		b.WriteByte('(')
		b.WriteString(index(p.Repetition))
		b.WriteByte(')')
	}
	if p.Component == 0 {
		return b.String()
	}
	b.WriteByte('.')
	b.WriteString(strconv.Itoa(p.Component))
	if p.Subcomponent != 0 {
		b.WriteByte('.')
		b.WriteString(strconv.Itoa(p.Subcomponent))
	}
	return b.String()
}

// index renders a wildcard-capable index.
func index(n int) string {
	if n == All {
		return "*"
	}
	return strconv.Itoa(n)
}

// ParsePath parses a path string in the grammar documented on [Path]. It is
// exact: no surrounding whitespace, no defaults, integers are positive
// decimals without a sign or leading zeros, and "*" is accepted only as a
// segment occurrence or field repetition. A component needs a field before
// it, so "PID.1" is rejected.
//
// The segment identifier is any non-empty run of bytes other than "[", "]",
// "-", ".", "(", ")", and whitespace, so unconventional identifiers can be
// addressed. It is not case-folded.
//
// On failure the error names the input, the byte offset, and the reason, and
// the returned path is the zero value.
func ParsePath(s string) (Path, error) {
	var p Path
	sc := pathScanner{input: s}

	segEnd := 0
	for segEnd < len(s) && !isPathDelimiter(s[segEnd]) {
		segEnd++
	}
	if segEnd == 0 {
		return Path{}, sc.errorf("expected a segment identifier")
	}
	p.Segment = s[:segEnd]
	sc.pos = segEnd

	if sc.peek() == '[' {
		sc.pos++
		n, err := sc.index("segment occurrence", true)
		if err != nil {
			return Path{}, err
		}
		if err := sc.expect(']'); err != nil {
			return Path{}, err
		}
		p.SegmentOccurrence = n
	}

	if sc.done() {
		return p, nil
	}
	if err := sc.expect('-'); err != nil {
		return Path{}, err
	}
	n, err := sc.index("field number", false)
	if err != nil {
		return Path{}, err
	}
	p.Field = n

	if sc.peek() == '(' {
		sc.pos++
		n, err := sc.index("repetition", true)
		if err != nil {
			return Path{}, err
		}
		if err := sc.expect(')'); err != nil {
			return Path{}, err
		}
		p.Repetition = n
	}

	if sc.done() {
		return p, nil
	}
	if err := sc.expect('.'); err != nil {
		return Path{}, err
	}
	n, err = sc.index("component", false)
	if err != nil {
		return Path{}, err
	}
	p.Component = n

	if sc.done() {
		return p, nil
	}
	if err := sc.expect('.'); err != nil {
		return Path{}, err
	}
	n, err = sc.index("subcomponent", false)
	if err != nil {
		return Path{}, err
	}
	p.Subcomponent = n

	if !sc.done() {
		return Path{}, sc.errorf("unexpected %q after the subcomponent", sc.peek())
	}
	return p, nil
}

// isPathDelimiter reports whether a byte ends a segment identifier.
func isPathDelimiter(b byte) bool {
	switch b {
	case '[', ']', '-', '.', '(', ')', ' ', '\t', '\r', '\n', '\v', '\f':
		return true
	}
	return false
}

// pathScanner is the cursor [ParsePath] moves through its input.
type pathScanner struct {
	input string
	pos   int
}

func (sc *pathScanner) done() bool { return sc.pos >= len(sc.input) }

// peek returns the current byte, or 0 at the end.
func (sc *pathScanner) peek() byte {
	if sc.done() {
		return 0
	}
	return sc.input[sc.pos]
}

func (sc *pathScanner) errorf(format string, args ...any) error {
	return fmt.Errorf("path %q: at offset %d: %s", sc.input, sc.pos, fmt.Sprintf(format, args...))
}

// expect consumes one specific byte or fails.
func (sc *pathScanner) expect(b byte) error {
	if sc.done() {
		return sc.errorf("expected %q at end of input", b)
	}
	if got := sc.peek(); got != b {
		return sc.errorf("expected %q, found %q", b, got)
	}
	sc.pos++
	return nil
}

// index consumes a positive integer, or "*" when wildcard is allowed.
func (sc *pathScanner) index(what string, wildcard bool) (int, error) {
	if wildcard && sc.peek() == '*' {
		sc.pos++
		return All, nil
	}
	start := sc.pos
	for !sc.done() && sc.peek() >= '0' && sc.peek() <= '9' {
		sc.pos++
	}
	digits := sc.input[start:sc.pos]
	switch {
	case digits == "":
		if sc.peek() == '*' {
			return 0, sc.errorf("%s cannot be a wildcard", what)
		}
		return 0, sc.errorf("expected a %s", what)
	case digits[0] == '0':
		sc.pos = start
		return 0, sc.errorf("%s must be a positive integer without leading zeros, found %q", what, digits)
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		sc.pos = start
		return 0, sc.errorf("%s %q is out of range", what, digits)
	}
	return n, nil
}
