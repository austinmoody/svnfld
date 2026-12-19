package spec

import (
	"fmt"
	"strings"

	"github.com/austinmoody/svnfld/hl7"
)

// FallbackVersion is the dictionary used when a message declares no shipped
// version.
const FallbackVersion = "2.5.1"

// Detection is the outcome of reading a message's declared HL7 version.
type Detection struct {
	// Version is the shipped version to use — the declared one when it is
	// shipped, an override when one was given, or [FallbackVersion].
	Version string
	// Declared is the trimmed, escape-decoded text of MSH-12 component 1 as
	// found in the message, or empty when there was none.
	Declared string
	// Fallback reports that Version is [FallbackVersion] because the
	// declared version was missing or not shipped. It is false when an
	// override was applied.
	Fallback bool
}

// DetectVersion reads the version a message declares in the first component
// of MSH-12, trims surrounding whitespace, and matches it exactly against
// [Versions]. When MSH-12 is absent, empty, or not a shipped version the
// result is [FallbackVersion] with Fallback set, and one diagnostic of kind
// [hl7.DiagnosticUnknownVersion] is appended to msg.Diagnostics — at most
// once, however many times detection runs. The diagnostic's span is MSH-12's
// when the field exists and nil otherwise.
//
// Detection never returns an error or panics, and never remaps one version
// to another: a declared 2.4 is 2.4, not 2.3 or 2.5.1.
func DetectVersion(msg *hl7.Message) Detection {
	declared, span := declaredVersion(msg)
	if isShipped(declared) {
		return Detection{Version: declared, Declared: declared}
	}
	addUnknownVersionDiagnostic(msg, declared, span)
	return Detection{Version: FallbackVersion, Declared: declared, Fallback: true}
}

// DetectVersionWithOverride is [DetectVersion] with an explicit version that
// wins over whatever the message declares. With an empty override it is
// exactly DetectVersion. With a shipped override it returns that version,
// the message's declared text, Fallback false, and adds no diagnostic — an
// override is the caller taking responsibility for the choice. A non-shipped
// override is a usage error: it returns an error and leaves the message
// untouched.
func DetectVersionWithOverride(msg *hl7.Message, override string) (Detection, error) {
	if override == "" {
		return DetectVersion(msg), nil
	}
	if !isShipped(override) {
		return Detection{}, fmt.Errorf("hl7 version %q is not shipped; available: %v", override, versions)
	}
	declared, _ := declaredVersion(msg)
	return Detection{Version: override, Declared: declared}, nil
}

// ForMessage detects the message's version and loads its dictionary in one
// call. The dictionary is never nil, because detection always resolves to a
// shipped version; a nil result would mean the embedded data is broken,
// which is a build defect rather than an input condition, so it panics.
func ForMessage(msg *hl7.Message) (*Dictionary, Detection) {
	detection := DetectVersion(msg)
	dict, err := Load(detection.Version)
	if err != nil {
		panic("spec: detected version does not load: " + err.Error())
	}
	return dict, detection
}

// declaredVersion returns the trimmed text of MSH-12 component 1 and the
// span of MSH-12, or "" and nil when the message has no such field.
func declaredVersion(msg *hl7.Message) (string, *hl7.Span) {
	if msg == nil {
		return "", nil
	}
	seg := msg.Segment("MSH")
	if seg == nil {
		return "", nil
	}
	field := seg.Field(12)
	if field == nil {
		return "", nil
	}
	span := field.Span
	if len(field.Repetitions) == 0 || len(field.Repetitions[0].Components) == 0 {
		return strings.TrimSpace(msg.Value(span)), &span
	}
	return strings.TrimSpace(msg.Value(field.Repetitions[0].Components[0].Span)), &span
}

// addUnknownVersionDiagnostic appends the fallback diagnostic unless the
// message already carries one.
func addUnknownVersionDiagnostic(msg *hl7.Message, declared string, span *hl7.Span) {
	if msg == nil {
		return
	}
	for _, d := range msg.Diagnostics {
		if d.Kind == hl7.DiagnosticUnknownVersion {
			return
		}
	}
	var text string
	switch {
	case span == nil:
		text = fmt.Sprintf("The message declares no HL7 version in MSH-12; using %s.", FallbackVersion)
	case declared == "":
		text = fmt.Sprintf("MSH-12 is empty; using HL7 version %s.", FallbackVersion)
	default:
		text = fmt.Sprintf("HL7 version %q declared in MSH-12 is not supported; using %s.", declared, FallbackVersion)
	}
	msg.Diagnostics = append(msg.Diagnostics, hl7.Diagnostic{
		Kind:    hl7.DiagnosticUnknownVersion,
		Message: text,
		Span:    span,
	})
}
