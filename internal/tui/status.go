package tui

import (
	"fmt"
	"strings"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
	"github.com/austinmoody/svnfld/hl7/spec"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// versionLabel renders the effective version and how it was chosen, in the
// exact forms the status line promises.
func versionLabel(det spec.Detection, override string) string {
	// Declared is message content; it must not carry control bytes to the
	// terminal.
	declared := termtext.Value([]byte(det.Declared))
	if override != "" {
		if declared == "" {
			return override + " (override, none declared)"
		}
		return override + " (override, declared " + declared + ")"
	}
	if det.Fallback {
		if declared == "" {
			return det.Version + " (fallback, none declared)"
		}
		return det.Version + " (fallback, declared " + declared + ")"
	}
	return det.Version + " (detected)"
}

// effectiveVersion is the override when set, else the detected version.
func effectiveVersion(det spec.Detection, override string) string {
	if override != "" {
		return override
	}
	return det.Version
}

// messageType renders MSH-9 as TYPE^EVENT, TYPE alone when there is no
// event, or "—" when there is no type.
func messageType(msg *hl7.Message) string {
	value := func(path string) string {
		p, err := hl7.ParsePath(path)
		if err != nil {
			return ""
		}
		m := msg.Resolve(p)
		if len(m) == 0 {
			return ""
		}
		return termtext.Value([]byte(msg.Value(m[0].Span)))
	}
	typ := value("MSH-9.1")
	if typ == "" {
		return "—"
	}
	if event := value("MSH-9.2"); event != "" {
		return typ + "^" + event
	}
	return typ
}

// statusLine composes the status line for a document. index and count are
// 1-based position and total; count <= 1 shows no position.
func statusLine(d *document, index, count int) string {
	parts := []string{messageType(d.msg)}
	// The modified marker sits early: on a narrow terminal the ellipsis
	// eats from the right, and unsaved state must never be what it eats.
	if d.dirty {
		parts = append(parts, "modified")
	}
	parts = append(parts, versionLabel(d.det, d.override))
	if count > 1 {
		parts = append(parts, fmt.Sprintf("%d of %d", index, count))
	}
	parts = append(parts, plural(len(d.msg.Segments), "segment"), plural(len(d.msg.Diagnostics), "diagnostic"))
	// The provenance goes last so that, on a narrow terminal, it is what
	// the ellipsis eats. An acknowledgement shows its classification in
	// place of a file name.
	if d.ackOf >= 0 {
		parts = append(parts, ackLabel(d.ackResult))
	} else if d.filename == "" {
		parts = append(parts, "stdin")
	} else {
		parts = append(parts, d.filename)
	}
	return strings.Join(parts, " │ ")
}

// ackLabel names an acknowledgement's classification for the status line.
// A reply with no usable MSA-1 reads "unclassifiable" rather than the
// library's "malformed": the reply itself may be a perfectly good message,
// it just does not say what it acknowledges.
func ackLabel(r mllp.Result) string {
	if r.Class == mllp.Malformed {
		return "ACK unclassifiable"
	}
	// The code is message content and must not carry control bytes.
	return "ACK " + r.Class.String() + " (" + termtext.Value([]byte(r.Code)) + ")"
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
