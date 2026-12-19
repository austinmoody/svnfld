package hl7

// Delimiters are the encoding characters a message declares in MSH-1 and
// MSH-2 (or FHS-1/FHS-2, or BHS-1/BHS-2).
//
// Each is a single byte: HL7 encoding characters are ASCII in practice, and
// splitting UTF-8 on an ASCII byte can never land inside a multi-byte
// character. Every delimiter below Field is optional, because MSH-2 may
// declare fewer than four characters. An undeclared delimiter is reported as
// absent rather than defaulted, and the level it would have separated is
// simply not decomposed.
type Delimiters struct {
	// Field separates fields; it is MSH-1 and is always present.
	Field byte
	// Component separates components. It is the first character of MSH-2.
	Component OptionalByte
	// Repetition separates field repetitions. It is the second character of
	// MSH-2.
	Repetition OptionalByte
	// Escape introduces and closes an escape sequence. It is the third
	// character of MSH-2.
	Escape OptionalByte
	// Subcomponent separates subcomponents. It is the fourth character of
	// MSH-2.
	Subcomponent OptionalByte
}

// OptionalByte is a delimiter a message may or may not have declared. The
// zero value is absent, which is distinct from a declared NUL byte.
type OptionalByte struct {
	// Byte is the declared character, meaningful only when Present.
	Byte byte
	// Present reports whether the message declared this delimiter at all.
	Present bool
}

// Declared returns an OptionalByte holding b.
func Declared(b byte) OptionalByte { return OptionalByte{Byte: b, Present: true} }

// StandardDelimiters is the conventional |^~\& set, assumed when no header
// segment declares otherwise.
func StandardDelimiters() Delimiters {
	return Delimiters{
		Field:        '|',
		Component:    Declared('^'),
		Repetition:   Declared('~'),
		Escape:       Declared('\\'),
		Subcomponent: Declared('&'),
	}
}
