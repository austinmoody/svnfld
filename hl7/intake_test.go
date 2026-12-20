package hl7

import (
	"bytes"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"MLLP framing", "\x0bMSH|^~\\&|APP\rPID|1\r\x1c\r", "MSH|^~\\&|APP\rPID|1"},
		{"start block only", "\x0bMSH|^~\\&|APP", "MSH|^~\\&|APP"},
		{"end block only", "MSH|^~\\&|APP\x1c\r", "MSH|^~\\&|APP"},
		{"leading whitespace", "  \t\r\nMSH|^~\\&|APP", "MSH|^~\\&|APP"},
		{"trailing whitespace", "MSH|^~\\&|APP \t\r\n", "MSH|^~\\&|APP"},
		{"inner line endings untouched", "MSH|^~\\&|A\r\nPID|1\rNK1|1\nOBX|1", "MSH|^~\\&|A\r\nPID|1\rNK1|1\nOBX|1"},
		{"inner tabs and spaces untouched", "MSH|^~\\&|A B\tC", "MSH|^~\\&|A B\tC"},
		{"already clean", "MSH|^~\\&|APP", "MSH|^~\\&|APP"},
		{"whitespace only", " \t\r\n", ""},
		{"empty", "", ""},
		// A lone 0x1C that is not part of the end-of-block pair is content.
		{"unpaired end block byte", "MSH|^~\\&|A\x1cB", "MSH|^~\\&|A\x1cB"},
		// A removed end-of-block leaves a line boundary, so content on either
		// side of it never shares a line — unless a terminator is already there.
		{"two frames, first without terminator", "\x0bMSH|^~\\&|A\x1c\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\rMSH|^~\\&|B"},
		{"two frames, first ends with CR", "\x0bMSH|^~\\&|A\r\x1c\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\rMSH|^~\\&|B"},
		{"two frames, first ends with LF", "\x0bMSH|^~\\&|A\n\x1c\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\nMSH|^~\\&|B"},
		{"two frames, first ends with CRLF", "\x0bMSH|^~\\&|A\r\n\x1c\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\r\nMSH|^~\\&|B"},
		{"CR between frames", "\x0bMSH|^~\\&|A\x1c\r\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\rMSH|^~\\&|B"},
		{"LF between frames", "\x0bMSH|^~\\&|A\x1c\r\n\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\nMSH|^~\\&|B"},
		{"CRLF between frames", "\x0bMSH|^~\\&|A\x1c\r\r\n\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\r\nMSH|^~\\&|B"},
		{"empty frame between two frames", "\x0bMSH|^~\\&|A\x1c\r\x0b\x1c\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\rMSH|^~\\&|B"},
		{"framing only at the start", "\x0b\x1c\r", ""},
		{"end-of-block pair inside unframed content", "MSH|^~\\&|A\rPID|1\x1c\rPV1|1", "MSH|^~\\&|A\rPID|1\rPV1|1"},
		{"content after the last end-of-block", "\x0bMSH|^~\\&|A\x1c\rtrailing", "MSH|^~\\&|A\rtrailing"},
		// The terminator may sit behind further framing bytes.
		{"CR after the next start-of-block", "\x0bMSH|^~\\&|A\x1c\r\x0b\rMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\rMSH|^~\\&|B"},
		{"CR after an empty frame", "\x0bMSH|^~\\&|A\x1c\r\x0b\x1c\r\rMSH|^~\\&|B", "MSH|^~\\&|A\rMSH|^~\\&|B"},
		// After a lone 0x1C the boundary is LF: normalize never itself
		// completes an end-of-block pair.
		{"lone end block byte before the end-of-block", "\x0bMSH|^~\\&|A\x1c\x1c\r\x0bMSH|^~\\&|B\x1c\r", "MSH|^~\\&|A\x1c\nMSH|^~\\&|B"},
		// A start-of-block is only dropped: a 0x0B inside a line does not
		// split it.
		{"start-of-block in the middle of a line", "MSH|^~\\&|A\rOBX|1|TX|||one\x0btwo||||||F", "MSH|^~\\&|A\rOBX|1|TX|||onetwo||||||F"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalize([]byte(tc.input))
			if string(got) != tc.want {
				t.Errorf("normalize(%q) = %q, want %q", tc.input, got, tc.want)
			}
			if bytes.IndexByte(got, 0x0B) >= 0 || bytes.Contains(got, []byte{0x1C, 0x0D}) {
				t.Error("framing bytes survived normalization")
			}
		})
	}
}

func TestNormalizeDoesNotCopyCleanInput(t *testing.T) {
	clean := []byte("MSH|^~\\&|APP\rPID|1")
	got := normalize(clean)
	if len(got) != len(clean) || &got[0] != &clean[0] {
		t.Error("already-clean input must be aliased, not copied")
	}

	// Trimming still aliases: it only moves the ends inwards.
	padded := []byte("  MSH|^~\\&|APP  ")
	trimmed := normalize(padded)
	if &trimmed[0] != &padded[2] {
		t.Error("trimming must alias the input rather than copying it")
	}

	// De-framing is the one case that has to build a new buffer.
	framedInput := []byte("\x0bMSH|^~\\&|APP\x1c\r")
	deframed := normalize(framedInput)
	if len(deframed) == 0 || &deframed[0] == &framedInput[1] {
		t.Error("de-framing should produce its own buffer")
	}
}

func TestIngestSplitsOnMSHBoundaries(t *testing.T) {
	frameA := "MSH|^~\\&|A|B|||20240101||ADT^A01|CTL1|P|2.5.1\rPID|1||X"
	frameB := "MSH|^~\\&|A|B|||20240101||ADT^A01|CTL2|P|2.5.1\rPID|1||Y"
	tests := []struct {
		name      string
		input     string
		wantKinds []ItemKind
		wantFirst string
		// wantSources, when set, pins the exact source of every item.
		wantSources []string
	}{
		{
			name:      "single message",
			input:     "MSH|^~\\&|A\rPID|1",
			wantKinds: []ItemKind{ItemMessage},
			wantFirst: "MSH|^~\\&|A\rPID|1",
		},
		{
			name:      "two concatenated messages",
			input:     "MSH|^~\\&|A\rPID|1\rMSH|^~\\&|B\rPID|2",
			wantKinds: []ItemKind{ItemMessage, ItemMessage},
			wantFirst: "MSH|^~\\&|A\rPID|1\r",
		},
		{
			name:      "content before the first message",
			input:     "stray line\rMSH|^~\\&|A\rPID|1",
			wantKinds: []ItemKind{ItemMessage, ItemMessage},
			wantFirst: "stray line\r",
		},
		{
			name:      "a segment merely starting with MSH is not a boundary",
			input:     "MSH|^~\\&|A\rMSHX|not a header",
			wantKinds: []ItemKind{ItemMessage},
			wantFirst: "MSH|^~\\&|A\rMSHX|not a header",
		},
		{
			name:      "envelope then message then envelope",
			input:     "FHS|^~\\&|F\rBHS|^~\\&|B\rMSH|^~\\&|A\rPID|1\rBTS|1\rFTS|1",
			wantKinds: []ItemKind{ItemEnvelope, ItemMessage, ItemEnvelope},
			wantFirst: "FHS|^~\\&|F\rBHS|^~\\&|B\r",
		},
		{
			name:        "two frames without trailing CR",
			input:       "\x0b" + frameA + "\x1c\r\x0b" + frameB + "\x1c\r",
			wantKinds:   []ItemKind{ItemMessage, ItemMessage},
			wantFirst:   frameA + "\r",
			wantSources: []string{frameA + "\r", frameB},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			items := Ingest([]byte(tc.input))
			if len(items) != len(tc.wantKinds) {
				t.Fatalf("items = %d, want %d", len(items), len(tc.wantKinds))
			}
			for i, want := range tc.wantKinds {
				if items[i].Kind != want {
					t.Errorf("item %d kind = %s, want %s", i, items[i].Kind, want)
				}
			}
			if got := string(items[0].Message.Source); got != tc.wantFirst {
				t.Errorf("first item source = %q, want %q", got, tc.wantFirst)
			}
			if tc.wantSources != nil {
				for i, want := range tc.wantSources {
					if got := string(items[i].Message.Source); got != want {
						t.Errorf("item %d source = %q, want %q", i, got, want)
					}
				}
			}
			assertNothingDropped(t, []byte(tc.input), items)
		})
	}
}

func TestIngestEmitsVerbatimSubslices(t *testing.T) {
	input := []byte("MSH|^~\\&|A\r\nPID|1\r\nMSH|^~\\&|B\r\nPID|2\r\n")
	items := Ingest(input)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	// Line endings inside an item survive: intake slices, it does not rejoin.
	for i, item := range items {
		if !bytes.Contains(item.Message.Source, []byte("\r\n")) {
			t.Errorf("item %d lost its CRLF terminators: %q", i, item.Message.Source)
		}
		if !bytes.Equal(item.Message.Serialize(), item.Message.Source) {
			t.Errorf("item %d does not round-trip", i)
		}
	}
	// Each item's source points into the normalized buffer, which for input
	// needing no de-framing is the input itself.
	if &items[0].Message.Source[0] != &input[0] {
		t.Error("the first item should alias the input")
	}
	second := bytes.Index(input, []byte("MSH|^~\\&|B"))
	if &items[1].Message.Source[0] != &input[second] {
		t.Error("the second item should alias the input at its MSH boundary")
	}
}

func TestIngestPerMessageDelimiters(t *testing.T) {
	items := Ingest([]byte("MSH|^~\\&|A\rPID|1||X^Y\rMSH#*+!%#B\rPID#1##X*Y"))
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[0].Message.Delimiters != StandardDelimiters() {
		t.Errorf("first message delimiters = %+v", items[0].Message.Delimiters)
	}
	if items[1].Message.Delimiters != nonstandardDelimiters() {
		t.Errorf("second message delimiters = %+v", items[1].Message.Delimiters)
	}
	for i, item := range items {
		field := item.Message.Segment("PID").Field(3)
		if field == nil {
			t.Fatalf("item %d has no PID-3", i)
		}
		if components := field.Repetitions[0].Components; len(components) != 2 {
			t.Errorf("item %d PID-3 components = %d, want 2", i, len(components))
		}
	}
}

func TestIngestBatchFixture(t *testing.T) {
	input := corpusFixture(t, "batch.hl7")
	items := Ingest(input)

	wantKinds := []ItemKind{ItemEnvelope, ItemMessage, ItemMessage, ItemMessage, ItemMessage, ItemMessage, ItemEnvelope}
	if len(items) != len(wantKinds) {
		t.Fatalf("items = %d, want %d", len(items), len(wantKinds))
	}
	for i, want := range wantKinds {
		if items[i].Kind != want {
			t.Errorf("item %d kind = %s, want %s", i, items[i].Kind, want)
		}
	}

	firstIDs := segmentIDs(items[0].Message)
	if len(firstIDs) != 2 || firstIDs[0] != "FHS" || firstIDs[1] != "BHS" {
		t.Errorf("leading envelope segments = %v, want [FHS BHS]", firstIDs)
	}
	lastIDs := segmentIDs(items[len(items)-1].Message)
	if len(lastIDs) != 2 || lastIDs[0] != "BTS" || lastIDs[1] != "FTS" {
		t.Errorf("trailing envelope segments = %v, want [BTS FTS]", lastIDs)
	}
	for _, i := range []int{1, 2, 3, 4, 5} {
		ids := segmentIDs(items[i].Message)
		if len(ids) == 0 || ids[0] != "MSH" {
			t.Errorf("item %d segments = %v, want a message starting with MSH", i, ids)
		}
	}
	assertNothingDropped(t, input, items)
}

func TestIngestAlwaysYieldsAnItem(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		want     DiagnosticKind
		wantKind ItemKind
	}{
		{"empty", "", DiagnosticEmptyInput, ItemMessage},
		{"whitespace only", " \t\r\n ", DiagnosticEmptyInput, ItemMessage},
		{"framing bytes only", "\x0b\x1c\r", DiagnosticEmptyInput, ItemMessage},
		{"no MSH", "PID|1||12345\rOBX|1", DiagnosticMissingHeaderSegment, ItemMessage},
		{"not HL7 at all", "hello, world", DiagnosticMissingHeaderSegment, ItemMessage},
		// Envelope segments with no message between them are still kept, and
		// still arrive as an envelope rather than as a message.
		{"envelope with no messages", "FHS|^~\\&|F\rFTS|1", DiagnosticMissingHeaderSegment, ItemEnvelope},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			items := Ingest([]byte(tc.input))
			if len(items) < 1 {
				t.Fatal("Ingest must always emit at least one item")
			}
			found := false
			for _, item := range items {
				if hasDiagnostic(item.Message, tc.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("no item carries a %s diagnostic", tc.want)
			}
			if items[0].Kind != tc.wantKind {
				t.Errorf("first item kind = %s, want %s", items[0].Kind, tc.wantKind)
			}
		})
	}

	t.Run("empty input emits exactly one item", func(t *testing.T) {
		items := Ingest(nil)
		if len(items) != 1 {
			t.Fatalf("items = %d, want 1", len(items))
		}
		if items[0].Kind != ItemMessage {
			t.Errorf("kind = %s, want %s", items[0].Kind, ItemMessage)
		}
	})
}

func TestIngestItemsRoundTrip(t *testing.T) {
	inputs := map[string][]byte{}
	for _, file := range loadCorpus(t) {
		inputs[file.Name] = file.Bytes
	}
	inputs["binary garbage"] = binaryGarbage
	for _, tc := range pathologicalInputs {
		inputs["pathological/"+tc.Name] = []byte(tc.Input)
	}

	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			items := Ingest(input)
			if len(items) == 0 {
				t.Fatal("Ingest emitted no items")
			}
			for i, item := range items {
				handed := item.Message.Source
				if !bytes.Equal(item.Message.Serialize(), handed) {
					t.Errorf("item %d does not serialize back to the bytes intake handed the parser", i)
				}
			}
			assertNothingDropped(t, input, items)
		})
	}
}

// assertNothingDropped checks that the items tile the normalized input exactly
// — no byte is duplicated, reordered, or discarded between normalization and
// the items intake emits.
func assertNothingDropped(t *testing.T, input []byte, items []Item) {
	t.Helper()
	var rejoined []byte
	for _, item := range items {
		rejoined = append(rejoined, item.Message.Source...)
	}
	normalized := normalize(input)
	if !bytes.Equal(rejoined, normalized) {
		t.Errorf("items rejoin to %q, want the normalized input %q", rejoined, normalized)
	}
}
