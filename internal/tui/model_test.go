package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/spec"
)

func TestMain(m *testing.M) {
	lipgloss.SetColorProfile(termenv.Ascii)
	os.Exit(m.Run())
}

// openModel builds a model over one message at 80×24.
func openModel(msg *hl7.Message, filename, override string) Model {
	return openModels([]*hl7.Message{msg}, filename, override)
}

func openModels(msgs []*hl7.Message, filename, override string) Model {
	m := newModel(msgs, filename, override)
	return resize(m, 80, 24)
}

func resize(m Model, w, h int) Model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(Model)
}

var specialKeys = map[string]tea.KeyType{
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"enter": tea.KeyEnter, "esc": tea.KeyEscape, "home": tea.KeyHome, "end": tea.KeyEnd,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "ctrl+c": tea.KeyCtrlC,
	"ctrl+n": tea.KeyCtrlN, "ctrl+p": tea.KeyCtrlP, "backspace": tea.KeyBackspace,
	"tab": tea.KeyTab, "shift+tab": tea.KeyShiftTab,
}

// press sends keys in order; each entry is a special key name or a string
// of runes typed one at a time. It returns the model and the last command.
func press(m Model, keys ...string) (Model, tea.Cmd) {
	var cmd tea.Cmd
	for _, k := range keys {
		if kt, ok := specialKeys[k]; ok {
			var next tea.Model
			next, cmd = m.Update(tea.KeyMsg{Type: kt})
			m = next.(Model)
			continue
		}
		for _, r := range k {
			var next tea.Model
			next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = next.(Model)
		}
	}
	return m, cmd
}

func view(m Model) string { return ansi.Strip(m.View()) }

func selectedPath(m Model) string {
	d := m.doc()
	i := d.tree.selectedNode()
	if i < 0 {
		return ""
	}
	return d.tree.tree.pathString(i)
}

// goTo moves the selection to the row with the path, expanding as needed.
func goTo(t *testing.T, m Model, path string) Model {
	t.Helper()
	d := m.doc()
	for i := range d.tree.tree.nodes {
		if d.tree.tree.pathString(i) == path {
			// Open every ancestor, then select.
			for p := d.tree.tree.nodes[i].parent; p >= 0; p = d.tree.tree.nodes[p].parent {
				d.tree.expanded[d.tree.tree.nodes[p].pos] = true
			}
			d.tree.refresh()
			if !d.tree.selectNode(i) {
				t.Fatalf("%s not visible", path)
			}
			m.syncDetail()
			return m
		}
	}
	t.Fatalf("no node %s", path)
	return m
}

func assertLinesFit(t *testing.T, m Model) {
	t.Helper()
	for i, line := range strings.Split(view(m), "\n") {
		if w := lipgloss.Width(line); w > m.width {
			t.Errorf("line %d is %d wide, window %d: %q", i, w, m.width, line)
		}
	}
}

func TestViewBasics(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "vxu_v04.hl7", "")
	v := view(m)
	for _, want := range []string{"VXU^V04", "2.5.1 (detected)", "11 segments", "vxu_v04.hl7", "0 diagnostics",
		"MSH", "Patient Identification", "/ filter", "q quit", "Segment", "Message Header"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	if lines := strings.Split(v, "\n"); len(lines) != 24 {
		t.Errorf("%d lines rendered, want 24", len(lines))
	}
	assertLinesFit(t, m)
	if selectedPath(m) != "MSH" {
		t.Errorf("initial selection %q", selectedPath(m))
	}
}

func TestNavigationKeys(t *testing.T) {
	m := openModel(parseInline(header+"PID|1||123||SMITH^JOHN^A|||F"), "", "")
	m, _ = press(m, "down")
	if selectedPath(m) != "MSH-1" {
		t.Errorf("down: %s", selectedPath(m))
	}
	m, _ = press(m, "k")
	if selectedPath(m) != "MSH" {
		t.Errorf("k: %s", selectedPath(m))
	}
	m, _ = press(m, "G")
	if selectedPath(m) != "PID-8" {
		t.Errorf("G: %s", selectedPath(m))
	}
	m, _ = press(m, "g")
	if selectedPath(m) != "MSH" {
		t.Errorf("g: %s", selectedPath(m))
	}
	m = goTo(t, m, "PID-5")
	m, _ = press(m, "right")
	if !strings.Contains(view(m), "PID-5.1") || selectedPath(m) != "PID-5" {
		t.Errorf("right did not expand in place: %s", selectedPath(m))
	}
	m, _ = press(m, "j", "j")
	if selectedPath(m) != "PID-5.2" {
		t.Errorf("j j: %s", selectedPath(m))
	}
	m, _ = press(m, "h")
	if selectedPath(m) != "PID-5" {
		t.Errorf("h from child: %s", selectedPath(m))
	}
	m, _ = press(m, "h")
	if strings.Contains(view(m), "PID-5.1") {
		t.Errorf("h did not collapse")
	}
	// Enter toggles a composite.
	m = goTo(t, m, "PID-5")
	m, _ = press(m, "enter")
	if !contains(paths(m.doc().tree), "PID-5.1") {
		t.Errorf("enter did not expand PID-5")
	}
	m, _ = press(m, "enter")
	if contains(paths(m.doc().tree), "PID-5.1") || selectedPath(m) != "PID-5" {
		t.Errorf("enter did not collapse PID-5 in place")
	}
	// Enter on a leaf opens the editor; Esc cancels it untouched.
	m = goTo(t, m, "PID-3")
	m, _ = press(m, "enter")
	if m.focus != focusEdit || m.prompt.Value() != "123" {
		t.Errorf("enter on a leaf: focus %v, editor %q", m.focus, m.prompt.Value())
	}
	m, _ = press(m, "esc")
	if m.focus != focusTree || selectedPath(m) != "PID-3" {
		t.Errorf("esc did not cancel the editor")
	}
	if !equalBytes(m.doc().msg.Source, parseInline(header+"PID|1||123||SMITH^JOHN^A|||F").Source) {
		t.Errorf("message bytes changed")
	}
	// w and s open their prompts; Esc cancels.
	m, _ = press(m, "w")
	if m.focus != focusPrompt || m.promptKind != promptSavePath {
		t.Errorf("w did not open the save prompt (focus %v)", m.focus)
	}
	m, _ = press(m, "esc", "s")
	if m.focus != focusPrompt || m.promptKind != promptSendTarget {
		t.Errorf("s did not open the send prompt (focus %v)", m.focus)
	}
	m, _ = press(m, "esc")
	if m.focus != focusTree {
		t.Errorf("esc did not close the prompt")
	}
}

func TestPagingAndScrollOnHeavyMessage(t *testing.T) {
	m := openModel(hl7.Parse([]byte(zHeavy)), "", "")
	m, _ = press(m, "pgdown")
	if m.doc().tree.selected != m.treeHeight() {
		t.Errorf("pgdown selected %d, want %d", m.doc().tree.selected, m.treeHeight())
	}
	// The selection must be visible after paging.
	if !strings.Contains(view(m), selectedPath(m)) {
		t.Errorf("selected %s not visible", selectedPath(m))
	}
	m, _ = press(m, "end")
	if !strings.Contains(view(m), selectedPath(m)) {
		t.Errorf("last row %s not visible", selectedPath(m))
	}
	m, _ = press(m, "pgup", "pgup", "pgup", "pgup", "pgup")
	if m.doc().tree.selected < 0 {
		t.Errorf("pgup went negative")
	}
	assertLinesFit(t, m)
}

func TestEmptyToggleAndVersionCycle(t *testing.T) {
	m := openModel(parseInline(header+"PID|1||123||SMITH"), "", "")
	m = goTo(t, m, "PID-3")
	m, _ = press(m, "e")
	if !m.doc().tree.showEmpty || !strings.Contains(view(m), "PID-2") {
		t.Errorf("e did not show empty fields")
	}
	if selectedPath(m) != "PID-3" {
		t.Errorf("e moved selection to %s", selectedPath(m))
	}
	// Full cycle of status strings on a 2.5.1 message.
	want := []string{"2.3 (override, declared 2.5.1)", "2.3.1 (override, declared 2.5.1)", "2.4 (override, declared 2.5.1)",
		"2.5 (override, declared 2.5.1)", "2.5.1 (override, declared 2.5.1)", "2.5.1 (detected)"}
	for _, w := range want {
		m, _ = press(m, "v")
		if !strings.Contains(view(m), w) {
			t.Errorf("after v: want %q in status; view:\n%s", w, strings.SplitN(view(m), "\n", 2)[0])
		}
		if !m.doc().tree.showEmpty {
			t.Errorf("e state lost across v")
		}
		if selectedPath(m) != "PID-3" {
			t.Errorf("v moved selection to %s", selectedPath(m))
		}
	}
	// A 2.4 message returns to exactly 2.4.
	m24 := openModel(parseInline(strings.Replace(header, "2.5.1", "2.4", 1)), "", "")
	for i := 0; i <= len(spec.Versions()); i++ {
		m24, _ = press(m24, "v")
	}
	if m24.doc().override != "" || m24.doc().version() != "2.4" || !strings.Contains(view(m24), "2.4 (detected)") {
		t.Errorf("2.4 message after a full cycle: override %q version %q", m24.doc().override, m24.doc().version())
	}
	// Names change, structure does not: with empties hidden, row count is stable across versions.
	m = openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	m = goTo(t, m, "PID-5")
	rows := len(m.doc().tree.rows)
	m, _ = press(m, "v") // 2.3
	if len(m.doc().tree.rows) != rows || selectedPath(m) != "PID-5" {
		t.Errorf("rows %d→%d, selection %s after v", rows, len(m.doc().tree.rows), selectedPath(m))
	}
	if m.doc().version() != "2.3" {
		t.Errorf("version %s", m.doc().version())
	}
	// Seed from --hl7-version.
	seeded := openModel(parseFixture(t, "vxu_v04.hl7"), "", "2.3")
	if !strings.Contains(view(seeded), "2.3 (override, declared 2.5.1)") {
		t.Errorf("seeded override missing from status")
	}
	// A 2.3-unknown field keeps its value and loses its name.
	seg23, _ := dict(t, "2.3").Segment("PID")
	seg251, _ := dict(t, "2.5.1").Segment("PID")
	n := len(seg251.Fields)
	if n <= len(seg23.Fields) {
		t.Skip("dictionary sizes do not differ")
	}
	late := openModel(parseInline(header+"PID|1"+strings.Repeat("|", n-1)+"LATE"), "", "")
	late = goTo(t, late, "PID-"+itoa(n))
	before := view(late)
	late, _ = press(late, "v")
	after := view(late)
	if !strings.Contains(before, "LATE") || !strings.Contains(after, "LATE") {
		t.Errorf("value missing: before %v after %v", strings.Contains(before, "LATE"), strings.Contains(after, "LATE"))
	}
	name251 := annotate(dict(t, "2.5.1"), "PID", position{Segment: 2, Field: n}).elemName()
	if !strings.Contains(before, name251) || strings.Contains(after, name251) {
		t.Errorf("name %q should appear only in 2.5.1", name251)
	}
}

func TestFilterKeys(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	m = goTo(t, m, "PID-5")
	m, _ = press(m, "right") // PID-5 open
	m, _ = press(m, "/", "d2637")
	if m.focus != focusFilter {
		t.Fatalf("focus %v", m.focus)
	}
	v := view(m)
	for _, want := range []string{"PID-3.1", "D26376273", "1 match", "enter apply", "esc clear"} {
		if !strings.Contains(v, want) {
			t.Errorf("filtered view lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "RXA") {
		t.Errorf("non-matching segment RXA still shown")
	}
	// Enter keeps the filter; navigation works; footer shows it.
	m, _ = press(m, "enter", "down")
	if m.focus != focusTree || !strings.Contains(view(m), `filter "d2637"`) {
		t.Errorf("enter did not keep the filter: focus %v", m.focus)
	}
	// v and e under an active filter re-evaluate.
	m, _ = press(m, "v", "e")
	if !strings.Contains(view(m), "1 match") {
		t.Errorf("match count lost after v/e")
	}
	// Esc restores prior expansion: PID-5 was open, PID-6 was not.
	m, _ = press(m, "/", "esc")
	if m.filter.Value() != "" || m.doc().tree.matched != nil {
		t.Errorf("esc did not clear")
	}
	if !contains(paths(m.doc().tree), "PID-5.1") {
		t.Errorf("PID-5 expansion not restored: %q", paths(m.doc().tree))
	}
	m = goTo(t, m, "PID-6")
	if m.doc().tree.expanded[m.doc().tree.tree.nodes[m.doc().tree.selectedNode()].pos] {
		t.Errorf("PID-6 left open by the filter")
	}
	// No match.
	m, _ = press(m, "/", "zzqq")
	if !strings.Contains(view(m), `no matches for "zzqq"`) || !strings.Contains(view(m), "0 matches") {
		t.Errorf("no-match row missing:\n%s", view(m))
	}
	if len(detailLines(m.doc().tree.tree, m.doc().layer, m.doc().tree.selectedNode())) != 0 {
		t.Errorf("detail pane not empty with no matches")
	}
	// Empty toggle under filter shows an empty match.
	m, _ = press(m, "esc")
	m = openModel(parseInline(header+"PID|1|||X"), "", "")
	m, _ = press(m, "/", "pid-3")
	if strings.Contains(view(m), "PID-3 ") {
		t.Errorf("empty PID-3 shown before e")
	}
	if !strings.Contains(view(m), "0 matches") {
		t.Errorf("hidden empty node counted as a match")
	}
	m, _ = press(m, "enter", "e")
	if !strings.Contains(view(m), "PID-3") || !strings.Contains(view(m), "1 match") {
		t.Errorf("empty PID-3 not matched after e:\n%s", view(m))
	}
	// q while typing is a character, not quit.
	m, cmd := press(m, "/", "q")
	if cmd != nil && m.quitting {
		t.Errorf("q in the filter quit")
	}
}

func TestRawViewKeys(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	m = goTo(t, m, "PID-5.1")
	m, _ = press(m, "r")
	if m.focus != focusRaw {
		t.Fatalf("focus %v", m.focus)
	}
	raw := m.View()
	if !strings.Contains(raw, highlightStyle.Render("Snow")) && !strings.Contains(ansi.Strip(raw), "Snow") {
		t.Errorf("raw view lacks the selected bytes")
	}
	ranges := m.doc().raw.highlight(m.doc().selectedSpan())
	if len(ranges) != 1 || ranges[0].line != 1 {
		t.Errorf("highlight ranges %v", ranges)
	}
	m, _ = press(m, "down")
	if selectedPath(m) != "PID-5.2" {
		t.Errorf("down in raw view: %s", selectedPath(m))
	}
	// Escapes stay raw.
	esc := openModel(parseInline(header+`PID|1||A \T\ B`), "", "")
	esc = goTo(t, esc, "PID-3")
	esc, _ = press(esc, "r")
	if !strings.Contains(view(esc), `\T\`) {
		t.Errorf("raw view decoded the escape")
	}
	// Segment highlight covers the line.
	m = goTo(t, m, "OBX[2]")
	ranges = m.doc().raw.highlight(m.doc().selectedSpan())
	if len(ranges) != 1 || ranges[0].start != 0 || ranges[0].end != len(m.doc().raw.lines[ranges[0].line]) {
		t.Errorf("segment ranges %v", ranges)
	}
	m, _ = press(m, "r")
	if m.focus != focusTree {
		t.Errorf("r did not return to the tree")
	}
	m, _ = press(m, "r", "esc")
	if m.focus != focusTree {
		t.Errorf("esc did not return to the tree")
	}
	// Garbage and MLLP input render.
	g := openModel(parseFixture(t, "garbage.hl7"), "", "")
	g, _ = press(g, "r")
	assertLinesFit(t, g)
	framed := openModel(firstMessage(t, readFile(t, filepath.Join("..", "..", "testdata", "mllp", "vxu_v04.mllp"))), "", "")
	framed, _ = press(framed, "r")
	if strings.Contains(view(framed), `\x0b`) || strings.Contains(view(framed), `\x1c`) {
		t.Errorf("framing bytes visible in raw view")
	}
}

func TestOverlaysAndQuit(t *testing.T) {
	m := openModel(parseInline(strings.Replace(header, "2.5.1", "2.9", 1)), "", "")
	m, _ = press(m, "?")
	// The full binding list no longer fits a 24-row window: every entry
	// must be in the text, and scrolling must reach the last one.
	for _, b := range keys.helpBindings() {
		if !strings.Contains(helpText(), b.Help().Desc) {
			t.Errorf("help lacks %q", b.Help().Desc)
		}
	}
	if v := view(m); !strings.Contains(v, "up") || !strings.Contains(v, "more") {
		t.Errorf("help overlay lacks the first entry or the scroll marker:\n%s", v)
	}
	m, _ = press(m, "end")
	if v := view(m); !strings.Contains(v, "force quit") {
		t.Errorf("scrolled help lacks the last entry:\n%s", v)
	}
	m, _ = press(m, "x")
	if m.focus != focusTree {
		t.Errorf("help not dismissed")
	}
	// q inside an overlay dismisses; it does not quit.
	m, _ = press(m, "?", "q")
	if m.quitting || m.focus != focusTree {
		t.Errorf("q in the help overlay quit or failed to dismiss (focus %v)", m.focus)
	}
	// Ctrl-C inside an overlay still quits.
	over, cmdC := press(m, "?", "ctrl+c")
	if cmdC == nil || !over.quitting {
		t.Errorf("ctrl+c in an overlay did not quit")
	}
	m, _ = press(m, "d")
	v := view(m)
	if !strings.Contains(v, "MSH-12") || !strings.Contains(v, string(hl7.DiagnosticUnknownVersion)) {
		t.Errorf("diagnostics overlay:\n%s", v)
	}
	if n := len(m.doc().msg.Diagnostics); n != 1 || !strings.Contains(v, "1 diagnostic") {
		t.Errorf("diagnostics = %d (%v); status line %q", n, m.doc().msg.Diagnostics, strings.SplitN(v, "\n", 2)[0])
	}
	m, _ = press(m, "enter")
	if m.focus != focusTree {
		t.Errorf("diagnostics not dismissed")
	}
	// Overlay from raw view returns to raw view.
	m, _ = press(m, "r", "?", "x")
	if m.focus != focusRaw {
		t.Errorf("overlay returned to %v, want raw", m.focus)
	}
	m, cmd := press(m, "q")
	if cmd == nil || !m.quitting {
		t.Errorf("q did not quit")
	}
	m2 := openModel(hl7.Parse(nil), "", "")
	_, cmd = press(m2, "ctrl+c")
	if cmd == nil {
		t.Errorf("ctrl+c did not quit")
	}
	// Ctrl-C quits from the filter input too, where q is a typed character.
	m3 := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	m3, cmd = press(m3, "/", "ctrl+c")
	if cmd == nil || !m3.quitting {
		t.Errorf("ctrl+c in the filter did not quit")
	}
}

func TestResizeAndStacked(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	if m.stacked() {
		t.Fatal("80 columns should be side by side")
	}
	assertLinesFit(t, m)
	m = resize(m, 50, 24)
	if !m.stacked() {
		t.Fatal("50 columns should stack")
	}
	v := view(m)
	if !strings.Contains(v, "MSH") || !strings.Contains(v, "Segment") || !strings.Contains(v, "───") {
		t.Errorf("stacked view lacks a pane:\n%s", v)
	}
	if lines := strings.Split(v, "\n"); len(lines) != 24 {
		t.Errorf("%d lines at 50x24", len(lines))
	}
	assertLinesFit(t, m)
	m = resize(m, 120, 40)
	if lines := strings.Split(view(m), "\n"); len(lines) != 40 {
		t.Errorf("%d lines at 120x40", len(lines))
	}
	assertLinesFit(t, m)
	m = resize(m, 5, 3)
	assertLinesFit(t, m)
	m = resize(m, 0, 0)
	if m.width != 5 || m.height != 3 {
		t.Errorf("0x0 resize was applied: %dx%d", m.width, m.height)
	}
}

func TestMultipleMessagesAndEmptyInput(t *testing.T) {
	var msgs []*hl7.Message
	for _, item := range hl7.Ingest(readFile(t, corpusPath("batch.hl7"))) {
		if item.Kind == hl7.ItemMessage {
			msgs = append(msgs, item.Message)
		}
	}
	m := openModels(msgs, "batch.hl7", "")
	if !strings.Contains(view(m), "1 of 5") {
		t.Errorf("batch status missing count")
	}
	empty := openModel(hl7.Parse(nil), "empty.hl7", "")
	v := view(empty)
	for _, want := range []string{"0 segments", "no segments", "2 diagnostics", "—"} {
		if !strings.Contains(v, want) {
			t.Errorf("empty view lacks %q:\n%s", want, v)
		}
	}
	empty, _ = press(empty, "down", "right", "left", "e", "v", "r", "down", "r", "/", "x", "esc", "d", "x")
	assertLinesFit(t, empty)
	none := openModels(nil, "", "")
	if len(none.docs) != 1 {
		t.Errorf("no messages produced %d docs", len(none.docs))
	}
}

func TestPathologicalInputsOpen(t *testing.T) {
	inputs := map[string]string{
		"no MSH":           "PID|1||123",
		"garbage":          "\x00\x01\xff\xfe binary",
		"short MSH-2":      "MSH|^|A|B\rPID|1",
		"nonstandard":      "MSH|#*+?%|A|B|||||ADT*A01|1|P|2.5.1\rPID|1||123*x+456",
		"truncated":        "MSH",
		"only whitespace":  "   \r\n  ",
		"envelope only":    "FHS|^~\\&\rBHS|^~\\&\rBTS|0\rFTS|1",
		"long OBX-5 value": header + "OBX|1|TX|x||" + strings.Repeat("long value ", 50),
	}
	for name, src := range inputs {
		t.Run(name, func(t *testing.T) {
			m := openModel(firstMessage(t, []byte(src)), "", "")
			assertLinesFit(t, m)
			if name == "no MSH" || name == "garbage" {
				v := view(m)
				if strings.Contains(v, "0 diagnostics") || !strings.Contains(v, "diagnostic") {
					t.Errorf("%s: diagnostics count missing or zero: %q", name, strings.SplitN(v, "\n", 2)[0])
				}
			}
			m, _ = press(m, "e", "down", "down", "right", "right", "v", "v", "/", "1", "enter", "r", "down", "r", "?", "x", "d", "x", "G", "g")
			assertLinesFit(t, m)
			if name == "no MSH" && !strings.Contains(view(m), "PID") {
				t.Errorf("PID missing")
			}
			if name == "nonstandard" {
				m = goTo(t, m, "PID-3")
				m, _ = press(m, "/", "esc", "right")
				if !contains(paths(m.doc().tree), "PID-3(2)") {
					t.Errorf("nonstandard repetition not split: %q", paths(m.doc().tree))
				}
			}
		})
	}
}

func TestDetailScroll(t *testing.T) {
	m := openModel(parseInline(header+"OBX|1|TX|x||"+strings.Repeat("long value ", 80)), "", "")
	m = goTo(t, m, "OBX-5")
	before := view(m)
	m, _ = press(m, "ctrl+n", "ctrl+n")
	if view(m) == before {
		t.Errorf("ctrl+n did not scroll the detail pane")
	}
	m, _ = press(m, "ctrl+p", "ctrl+p")
	if view(m) != before {
		t.Errorf("ctrl+p did not scroll back")
	}
}

func equalBytes(a, b []byte) bool { return string(a) == string(b) }

func itoa(n int) string { return strconv.Itoa(n) }

// TestSweepEverything drives every corpus fixture and every MLLP frame
// through the whole key surface and asserts nothing panics and nothing
// renders wider than the window.
func TestSweepEverything(t *testing.T) {
	var files []string
	files = append(files, corpusFiles(t)...)
	files = append(files, mllpFiles(t)...)
	script := []string{"right", "down", "right", "down", "right", "e", "v", "v", "v", "v", "v", "v",
		"/", "a", "enter", "G", "r", "down", "down", "r", "?", "x", "d", "x", "/", "esc", "e", "pgdown", "pgup", "end", "home"}
	for _, path := range files {
		for _, item := range hl7.Ingest(readFile(t, path)) {
			m := openModel(item.Message, filepath.Base(path), "")
			for _, size := range [][2]int{{80, 24}, {50, 20}, {132, 50}} {
				m = resize(m, size[0], size[1])
				assertLinesFit(t, m)
				// Expand every node so the sweep sees the whole tree.
				d := m.doc()
				for i := range d.tree.tree.nodes {
					d.tree.expanded[d.tree.tree.nodes[i].pos] = true
				}
				d.tree.refresh()
				for i := 0; i < len(d.tree.rows); i += 7 {
					d.tree.selected = i
					m.syncDetail()
					assertLinesFit(t, m)
				}
				m, _ = press(m, script...)
				assertLinesFit(t, m)
			}
		}
	}
}

// TestNoEscapeBytesReachTheTerminal injects ESC through every message
// field the screen shows outside a value column — MSH-9 (status line),
// MSH-12 as an HL7 hex escape (version label), a segment identifier (tree
// rows, detail pane, diagnostics overlay) — and asserts that, with styling
// disabled, no frame contains a raw ESC byte.
func TestNoEscapeBytesReachTheTerminal(t *testing.T) {
	src := "MSH|^~\\&|A|B|C|D|20240101||ADT\x1b]52;c;evil\x07^A01|1|P|2.\\X1B\\[31m5\rP\x1b[9D|1||X\x1b[2J\r"
	m := openModel(firstMessage(t, []byte(src)), "f.hl7", "")
	frames := []Model{m}
	step := func(keys ...string) {
		m, _ = press(m, keys...)
		frames = append(frames, m)
	}
	step("down", "down", "down")
	step("G")
	step("e")
	step("r")
	step("r", "d")
	step("x", "?")
	step("x", "/", "x", "esc")
	for i, f := range frames {
		if v := f.View(); strings.Contains(v, "\x1b") {
			t.Errorf("frame %d contains a raw ESC byte:\n%s", i, strings.ReplaceAll(v, "\x1b", "<ESC>"))
		}
	}
	for _, want := range []string{`ADT\x1b]52;c;evil\x07^A01`, `declared 2.\x1b[31m5`, `P\x1b[9D`} {
		if !strings.Contains(view(m), want) && !strings.Contains(view(frames[0]), want) {
			t.Errorf("escaped form %q not shown", want)
		}
	}
}

// TestSeededOverrideWrapsToDetected pins the version-cycle contract when the
// override was seeded with --hl7-version: wrapping past the last shipped
// version restores the message's own detection, never the seed.
func TestSeededOverrideWrapsToDetected(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "2.3")
	if !strings.Contains(view(m), "2.3 (override, declared 2.5.1)") {
		t.Fatalf("seed missing: %s", strings.SplitN(view(m), "\n", 2)[0])
	}
	for m.doc().override != "" {
		m, _ = press(m, "v")
	}
	if got := m.doc().version(); got != "2.5.1" {
		t.Errorf("after wrap: version %q, want 2.5.1", got)
	}
	if !strings.Contains(view(m), "2.5.1 (detected)") {
		t.Errorf("after wrap: status %q", strings.SplitN(view(m), "\n", 2)[0])
	}
	// A seeded open on an unknown declared version still attaches the
	// fallback diagnostic and shows the fallback once the seed is cycled off.
	u := openModel(parseInline(strings.Replace(header, "2.5.1", "2.9", 1)), "", "2.3")
	if len(u.doc().msg.Diagnostics) != 1 {
		t.Fatalf("seeded 2.9 open: %d diagnostics, want 1", len(u.doc().msg.Diagnostics))
	}
	if !strings.Contains(view(u), "1 diagnostic") {
		t.Errorf("diagnostic count missing from status")
	}
	for u.doc().override != "" {
		u, _ = press(u, "v")
	}
	if !strings.Contains(view(u), "2.5.1 (fallback, declared 2.9)") {
		t.Errorf("after wrap: status %q", strings.SplitN(view(u), "\n", 2)[0])
	}
}

// TestEscClearsKeptFilterFromTree covers Esc pressed with the tree focused
// while a filter kept with Enter is applied.
func TestEscClearsKeptFilterFromTree(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	m = goTo(t, m, "PID-5")
	m, _ = press(m, "right", "/", "d2637", "enter")
	if m.focus != focusTree || m.doc().tree.matched == nil {
		t.Fatalf("filter not kept: focus %v", m.focus)
	}
	m, _ = press(m, "esc")
	if m.filter.Value() != "" || m.doc().tree.matched != nil {
		t.Errorf("esc in the tree did not clear the filter")
	}
	if !contains(paths(m.doc().tree), "PID-5.1") {
		t.Errorf("expansion snapshot not restored")
	}
}

// TestRowFormatAndTruncation asserts the literal row shape the tree spec
// promises, and the ellipsis on a value wider than the pane.
func TestRowFormatAndTruncation(t *testing.T) {
	m := openModel(parseInline(header+"PID|1||123||SMITH^JOHN"), "", "")
	m = goTo(t, m, "PID-5")
	m, _ = press(m, "right")
	var leaf string
	for _, line := range strings.Split(view(m), "\n") {
		if strings.Contains(line, "PID-5.1") {
			leaf = line
		}
	}
	if leaf == "" || !strings.Contains(leaf, "Family Name FN") || !strings.Contains(leaf, "SMITH") {
		t.Errorf("leaf row %q lacks path/name/type/value", leaf)
	}
	long := openModel(parseInline(header+"OBX|1|TX|x||"+strings.Repeat("wide ", 60)), "", "")
	long = goTo(t, long, "OBX-5")
	if !strings.Contains(view(long), "…") {
		t.Errorf("long value not truncated with an ellipsis")
	}
}

// TestOverlayScrolls pins that overlay content taller than the body is
// reachable by scrolling, with a marker saying how much lies below.
func TestOverlayScrolls(t *testing.T) {
	m := openModel(parseFixture(t, "vxu_v04.hl7"), "", "")
	m = resize(m, 80, 10) // window of 5 content lines; help has ~21
	m, _ = press(m, "?")
	v := view(m)
	if !strings.Contains(v, "more") {
		t.Fatalf("no overflow marker on a clipped overlay:\n%s", v)
	}
	m, _ = press(m, "G")
	v = view(m)
	if !strings.Contains(v, keys.Quit.Help().Desc) {
		t.Errorf("End did not reach the last help line:\n%s", v)
	}
	if strings.Contains(v, "more") {
		t.Errorf("overflow marker still shown at the bottom")
	}
	m, _ = press(m, "g")
	if !strings.Contains(view(m), "more") {
		t.Errorf("Home did not return to the top")
	}
	// Scroll keys do not dismiss; any other key does; reopening resets.
	m, _ = press(m, "down", "down")
	if m.focus != focusHelp {
		t.Fatalf("scrolling dismissed the overlay")
	}
	m, _ = press(m, "x")
	if m.focus != focusTree {
		t.Fatalf("overlay not dismissed")
	}
	m, _ = press(m, "?")
	if !strings.Contains(view(m), "more") || m.overlayOffset != 0 {
		t.Errorf("reopened overlay did not reset to the top")
	}
}
