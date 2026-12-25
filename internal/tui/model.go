package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/internal/termtext"
)

// focus is which part of the screen receives keys.
type focus int

const (
	focusTree focus = iota
	focusFilter
	focusRaw
	focusHelp
	focusDiagnostics
	focusEdit      // the inline value editor is open
	focusPrompt    // a save-path or send-target prompt is open
	focusQuitGuard // the unsaved-changes guard is showing
)

// promptKind is what the shared prompt input is asking for.
type promptKind int

const (
	promptSavePath promptKind = iota
	promptSendTarget
)

// minSideBySide is the narrowest terminal that shows the panes side by
// side; below it the detail pane stacks under the tree.
const minSideBySide = 80

// Model is the viewer's Bubble Tea model. Construct it with [newModel].
type Model struct {
	docs    []*document
	current int

	width, height int
	focus         focus
	prevFocus     focus // where to return from an overlay

	filter         textinput.Model
	filterSnapshot map[position]bool // expansion set before '/' was pressed
	treeOffset     int               // first visible tree row, kept across frames
	detail         viewport.Model
	detailNode     int // node the detail viewport holds; -1 for none
	rawOffset      int // first visible raw line, kept across frames
	overlayOffset  int // scroll position of the help/diagnostics overlay
	quitting       bool

	prompt        textinput.Model // shared by the inline editor and the prompts
	promptKind    promptKind
	editSpan      hl7.Span      // element being edited, captured when the editor opens
	editPath      string        // its rendered path, for the editor title
	editOrig      string        // decoded value when the editor opened
	notice        string        // transient footer message, cleared on the next key
	inputDocs     int           // documents opened from the input, fixed at open
	lastTarget    string        // last MLLP target sent to, this session only
	sending       bool          // a send is in flight
	sendingFrom   int           // the document being sent, so its ACK attaches to it even if the user navigates away
	sendTimeout   time.Duration // injectable for tests; zero means the client default
	quitAfterSave bool          // the quit guard's save choice: quit once saved
}

// newModel builds the model over the input's messages, showing the first.
func newModel(msgs []*hl7.Message, filename, override string) Model {
	m := Model{width: 80, height: 24}
	for _, msg := range msgs {
		m.docs = append(m.docs, newDocument(msg, filename, override))
	}
	if len(m.docs) == 0 {
		m.docs = []*document{newDocument(hl7.Parse(nil), filename, override)}
	}
	m.inputDocs = len(m.docs)
	m.filter = textinput.New()
	m.filter.Prompt = "/"
	m.filter.CharLimit = 200
	m.prompt = textinput.New()
	m.prompt.CharLimit = 512
	m.detail = viewport.New(0, 0)
	m.detailNode = -2
	m.layout()
	m.syncDetail()
	return m
}

func (m *Model) doc() *document { return m.docs[m.current] }

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// A pty with no size reports 0×0; keep the defaults rather than
		// render nothing.
		if msg.Width > 0 && msg.Height > 0 {
			m.width, m.height = msg.Width, msg.Height
		}
		m.layout()
		m.scroll()
		m.detailNode = -2
		m.syncDetail()
		return m, nil
	case sendResultMsg:
		m.finishSend(msg)
		m.scroll()
		m.syncDetail()
		return m, nil
	case tea.KeyMsg:
		next, cmd := m.handleKey(msg)
		nm := next.(Model)
		nm.scroll()
		nm.syncDetail()
		return nm, cmd
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.notice = "" // a notice shows until the next key
	switch m.focus {
	case focusEdit:
		return m.handleEditKey(msg)
	case focusPrompt:
		return m.handlePromptKey(msg)
	case focusQuitGuard:
		return m.handleGuardKey(msg)
	case focusHelp, focusDiagnostics:
		// Navigation keys scroll the overlay; any other key dismisses it —
		// q included; only Ctrl-C keeps its quit-immediately meaning here.
		if key.Matches(msg, keys.ForceQuit) {
			m.quitting = true
			return m, tea.Quit
		}
		switch {
		case key.Matches(msg, keys.Down):
			m.overlayOffset++
		case key.Matches(msg, keys.Up):
			m.overlayOffset = max(m.overlayOffset-1, 0)
		case key.Matches(msg, keys.PageDown):
			m.overlayOffset += m.overlayWindow()
		case key.Matches(msg, keys.PageUp):
			m.overlayOffset = max(m.overlayOffset-m.overlayWindow(), 0)
		case key.Matches(msg, keys.Top):
			m.overlayOffset = 0
		case key.Matches(msg, keys.Bottom):
			m.overlayOffset = 1 << 20 // clamped against the content when rendered
		default:
			m.focus = m.prevFocus
		}
		return m, nil
	case focusFilter:
		return m.handleFilterKey(msg)
	}
	if key.Matches(msg, keys.ForceQuit) {
		m.quitting = true
		return m, tea.Quit
	}
	if key.Matches(msg, keys.Quit) {
		cmd := m.requestQuit()
		return m, cmd
	}
	d := m.doc()
	t := d.tree
	switch {
	case key.Matches(msg, keys.Help):
		m.prevFocus, m.focus = m.focus, focusHelp
		m.overlayOffset = 0
	case key.Matches(msg, keys.Diagnostics):
		m.prevFocus, m.focus = m.focus, focusDiagnostics
		m.overlayOffset = 0
	case key.Matches(msg, keys.Filter):
		m.filterSnapshot = copyExpansion(t.expanded)
		m.focus = focusFilter
		m.filter.Focus()
		return m, textinput.Blink
	case key.Matches(msg, keys.Raw):
		if m.focus == focusRaw {
			m.focus = focusTree
		} else {
			m.focus = focusRaw
		}
	case key.Matches(msg, keys.Cancel):
		if m.focus == focusRaw {
			m.focus = focusTree
		} else if m.filter.Value() != "" {
			// Esc in the tree clears a kept filter without a trip
			// through the filter input.
			m.clearFilter()
		} else if d.ackOf >= 0 && d.ackOf < len(m.docs) {
			// Esc on an acknowledgement returns to the message it
			// acknowledged, untouched.
			m.switchDoc(d.ackOf)
		}
	case key.Matches(msg, keys.Empty):
		t.showEmpty = !t.showEmpty
		d.rebuild(m.filter.Value())
	case key.Matches(msg, keys.Version):
		d.cycleVersion()
		d.rebuild(m.filter.Value())
	case key.Matches(msg, keys.Save):
		if m.sending {
			m.notice = sendingNotice
			return m, nil
		}
		cmd := m.startSave(false)
		return m, cmd
	case key.Matches(msg, keys.Send):
		if m.sending {
			m.notice = sendingNotice
			return m, nil
		}
		m.openSendPrompt()
		return m, textinput.Blink
	case key.Matches(msg, keys.Up):
		t.moveBy(-1)
	case key.Matches(msg, keys.Down):
		t.moveBy(1)
	case key.Matches(msg, keys.PageUp):
		t.moveBy(-m.treeHeight())
	case key.Matches(msg, keys.PageDown):
		t.moveBy(m.treeHeight())
	case key.Matches(msg, keys.Top):
		t.first()
	case key.Matches(msg, keys.Bottom):
		t.last()
	case key.Matches(msg, keys.Right):
		if m.focus == focusTree {
			t.expand()
		}
	case key.Matches(msg, keys.Toggle):
		if m.focus == focusTree {
			cmd := m.enterOnSelection()
			return m, cmd
		}
	case key.Matches(msg, keys.Left):
		if m.focus == focusTree {
			t.collapse()
		}
	case key.Matches(msg, keys.DetailDown):
		m.detail.ScrollDown(1)
	case key.Matches(msg, keys.DetailUp):
		m.detail.ScrollUp(1)
	case key.Matches(msg, keys.NextDoc):
		m.switchDoc((m.current + 1) % len(m.docs))
	case key.Matches(msg, keys.PrevDoc):
		m.switchDoc((m.current + len(m.docs) - 1) % len(m.docs))
	case key.Matches(msg, keys.Close):
		m.closeDoc()
	}
	return m, nil
}

func (m Model) handleFilterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := m.doc()
	switch {
	case key.Matches(msg, keys.ForceQuit):
		// Ctrl-C quits from anywhere, the filter input included; q stays
		// typeable here.
		m.quitting = true
		return m, tea.Quit
	case key.Matches(msg, keys.Accept):
		m.focus = focusTree
		m.filter.Blur()
		return m, nil
	case key.Matches(msg, keys.Cancel):
		m.clearFilter()
		m.focus = focusTree
		return m, nil
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	d.tree.matched = matchNodes(d.tree.tree, m.filter.Value(), d.tree.showEmpty)
	d.tree.refresh()
	return m, cmd
}

// clearFilter removes an applied filter and restores the expansion state
// snapshotted when it was opened.
func (m *Model) clearFilter() {
	d := m.doc()
	m.filter.SetValue("")
	m.filter.Blur()
	d.tree.matched = nil
	if m.filterSnapshot != nil {
		d.tree.expanded = m.filterSnapshot
		m.filterSnapshot = nil
	}
	d.tree.refresh()
}

func copyExpansion(in map[position]bool) map[position]bool {
	out := make(map[position]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// Layout.

func (m *Model) stacked() bool { return m.width < minSideBySide }

// bodyHeight is the rows available to the panes: everything but the status
// line and the footer.
func (m *Model) bodyHeight() int { return max(m.height-2, 1) }

func (m *Model) treeWidth() int {
	if m.stacked() {
		return m.width
	}
	return m.width / 2
}

func (m *Model) detailWidth() int {
	if m.stacked() {
		return m.width
	}
	return m.width - m.treeWidth() - 1 // one column of separator
}

func (m *Model) treeHeight() int {
	if m.stacked() {
		return max(m.bodyHeight()/2, 1)
	}
	return m.bodyHeight()
}

func (m *Model) detailHeight() int {
	if m.stacked() {
		return max(m.bodyHeight()-m.treeHeight()-1, 1)
	}
	return m.bodyHeight()
}

func (m *Model) layout() {
	m.detail.Width = m.detailWidth()
	m.detail.Height = m.detailHeight()
	m.filter.Width = max(min(m.width-48, 40), 8)
	m.prompt.Width = max(min(m.width-30, 60), 8)
}

// View implements tea.Model.
func (m Model) View() string {
	if m.quitting {
		return ""
	}
	d := m.doc()
	status := fit(statusStyle.Render(fit(statusLine(d, m.current+1, len(m.docs)), m.width)), m.width)
	var body string
	switch m.focus {
	case focusHelp:
		body = m.overlay("Keys", helpText())
	case focusDiagnostics:
		body = m.overlay("Diagnostics", m.diagnosticsText())
	default:
		body = m.panes()
	}
	return status + "\n" + body + "\n" + m.footer()
}

// panes renders the tree (or raw) pane and the detail pane.
func (m Model) panes() string {
	left := m.leftPane()
	right := m.detailPane()
	if m.stacked() {
		sep := borderStyle.Render(strings.Repeat("─", m.width))
		return left + "\n" + sep + "\n" + right
	}
	sep := borderStyle.Render(strings.TrimRight(strings.Repeat("│\n", m.bodyHeight()), "\n"))
	return lipgloss.JoinHorizontal(lipgloss.Top, left, sep, right)
}

func (m Model) leftPane() string {
	if m.focus == focusRaw {
		return m.rawPane()
	}
	return m.treePane()
}

// treePane renders the visible window of rows around the selection.
func (m Model) treePane() string {
	d := m.doc()
	t := d.tree
	w, h := m.treeWidth(), m.treeHeight()
	lines := make([]string, 0, h)
	if len(t.rows) == 0 {
		placeholder := "no segments"
		if q := m.filter.Value(); q != "" {
			placeholder = fmt.Sprintf("no matches for %q", q)
		}
		lines = append(lines, fit(placeholder, w))
	} else {
		// Update persists the offset; re-clamp here because tests (and
		// helpers) may move the selection without a key event.
		offset := clampOffset(m.treeOffset, t.selected, len(t.rows), h)
		pathWidth := m.pathColumn(t, offset, h)
		for i := offset; i < len(t.rows) && i < offset+h; i++ {
			line := m.treeRow(d, t.rows[i], pathWidth, w)
			if i == t.selected {
				line = selectedStyle.Render(line)
			}
			lines = append(lines, line)
		}
	}
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return strings.Join(lines, "\n")
}

// pathColumn is the width of the path column for the visible rows.
func (m Model) pathColumn(t *treeState, offset, h int) int {
	width := 0
	for i := offset; i < len(t.rows) && i < offset+h; i++ {
		r := t.rows[i]
		if n := r.depth*2 + lipgloss.Width(t.tree.pathString(r.node)); n > width {
			width = n
		}
	}
	return min(width, 24)
}

// treeRow renders one row: indent, path, spec name and type when known,
// and the value truncated to the pane.
func (m Model) treeRow(d *document, r row, pathWidth, w int) string {
	tr := d.tree.tree
	n := &tr.nodes[r.node]
	indent := strings.Repeat("  ", r.depth)
	marker := " "
	if len(n.children) > 0 {
		if d.tree.expanded[n.pos] {
			marker = "▾"
		} else {
			marker = "▸"
		}
	}
	path := indent + tr.pathString(r.node)
	head := marker + " " + padRight(path, pathWidth)
	in := annotate(d.layer, tr.segmentID(r.node), n.pos)
	var meta string
	if n.pos.Field == 0 {
		if in.segmentOK {
			meta = in.segmentName
		}
	} else if in.elemOK {
		meta = in.name + " " + in.dataType
	}
	value := termtext.Value([]byte(tr.value(r.node)))
	var line string
	switch {
	case n.virtual:
		line = head + "  " + nameStyle.Render(meta)
		line = virtualStyle.Render(fit(ansi.Strip(line), w))
	case meta != "":
		line = head + "  " + nameStyle.Render(meta) + "  " + value
	default:
		line = head + "  " + value
	}
	return fit(line, w)
}

// rawPane renders the source with the selected element highlighted and the
// highlight scrolled into view.
func (m Model) rawPane() string {
	d := m.doc()
	w, h := m.treeWidth(), m.treeHeight()
	ranges := d.raw.highlight(d.selectedSpan())
	rendered := d.raw.render(ranges, highlightStyle)
	offset := m.rawOffset
	if len(ranges) > 0 {
		offset = clampOffset(offset, firstLine(ranges), len(rendered), h)
	} else {
		offset = min(offset, max(len(rendered)-h, 0))
	}
	lines := make([]string, 0, h)
	for i := offset; i < len(rendered) && i < offset+h; i++ {
		lines = append(lines, fit(rendered[i], w))
	}
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return strings.Join(lines, "\n")
}

// syncDetail loads the selected node's detail lines into the detail
// viewport, wrapped to its width, scrolling back to the top when the
// selection has changed. Content is re-rendered on every key because a
// version change or toggle can alter it without moving the selection.
func (m *Model) syncDetail() {
	d := m.doc()
	sel := d.tree.selectedNode()
	w := m.detailWidth()
	lines := detailLines(d.tree.tree, d.layer, sel)
	// The label column follows the longest label rather than a fixed width,
	// so a value never butts against its label however long the label is.
	labelWidth := 0
	for _, l := range lines {
		if n := len([]rune(l.label)); n > labelWidth {
			labelWidth = n
		}
	}
	labelWidth++ // at least one space between label and value
	var sb strings.Builder
	for _, l := range lines {
		label := labelStyle.Render(padRight(l.label, labelWidth))
		for i, part := range strings.Split(l.value, "\n") {
			if i > 0 {
				label = strings.Repeat(" ", labelWidth)
			}
			sb.WriteString(lipgloss.NewStyle().Width(w).Render(label + part))
			sb.WriteByte('\n')
		}
	}
	m.detail.SetContent(strings.TrimRight(sb.String(), "\n"))
	if sel != m.detailNode {
		m.detail.GotoTop()
		m.detailNode = sel
	}
}

// detailPane renders the detail viewport, or the inline editor while one is
// open.
func (m Model) detailPane() string {
	if m.focus == focusEdit {
		return m.editPane()
	}
	return m.detail.View()
}

// overlay renders a titled full-body panel in place of the panes. Content
// taller than the body scrolls through a window; the hint line says how
// much lies below, so nothing is ever silently unreachable.
func (m Model) overlay(title, text string) string {
	h := m.bodyHeight()
	content := strings.Split(strings.TrimRight(text, "\n"), "\n")
	window := m.overlayWindow()
	offset := min(max(m.overlayOffset, 0), max(len(content)-window, 0))
	end := min(offset+window, len(content))
	hint := "press any key to return"
	if below := len(content) - end; below > 0 {
		hint = fmt.Sprintf("… %d more — ↓/PgDn to scroll, any other key returns", below)
	} else if offset > 0 {
		hint = "↑/PgUp to scroll back, any other key returns"
	}
	lines := []string{titleStyle.Render(title), ""}
	lines = append(lines, content[offset:end]...)
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, footerStyle.Render(hint))
	for i := range lines {
		lines[i] = fit(lines[i], m.width)
	}
	return strings.Join(lines, "\n")
}

// overlayWindow is how many content lines an overlay can show: the body
// minus the title, its blank line, and the hint line.
func (m Model) overlayWindow() int {
	return max(m.bodyHeight()-3, 1)
}

// diagnosticsText lists every diagnostic with its path when it has a span.
func (m Model) diagnosticsText() string {
	d := m.doc()
	if len(d.msg.Diagnostics) == 0 {
		return "no diagnostics"
	}
	var sb strings.Builder
	for _, diag := range d.msg.Diagnostics {
		where := "—"
		if diag.Span != nil {
			if hit, ok := d.msg.HitAt(diag.Span.Start); ok {
				where = termtext.Value([]byte(d.msg.PathOf(hit).String()))
			}
		}
		fmt.Fprintf(&sb, "%-12s %-24s %s\n", where, diag.Kind, diag.Message)
	}
	return sb.String()
}

// footer shows the filter input while filtering, the applied filter and its
// match count when one is set, and otherwise the bindings for the focus.
func (m Model) footer() string {
	var text string
	switch m.focus {
	case focusFilter:
		text = m.filter.View() + "  " + m.matchCount() + "  " + renderBindings([]key.Binding{keys.Accept, keys.Cancel})
	case focusEdit:
		text = renderBindings(keys.editorFooterBindings())
	case focusPrompt:
		text = m.prompt.View() + "  " + renderBindings(keys.promptFooterBindings())
	case focusQuitGuard:
		text = "unsaved changes — " + renderBindings(keys.guardFooterBindings())
	case focusRaw:
		text = m.filterSummary() + renderBindings(keys.rawFooterBindings())
	default:
		bindings := keys.footerBindings()
		if m.doc().ackOf >= 0 {
			bindings = keys.ackFooterBindings()
		}
		text = m.filterSummary() + renderBindings(bindings)
	}
	if m.notice != "" {
		text = noticeStyle.Render(m.notice) + "  " + text
	} else if m.sending {
		text = "sending to " + m.lastTarget + "…  " + text
	}
	return fit(footerStyle.Render(fit(text, m.width)), m.width)
}

func (m Model) filterSummary() string {
	if q := m.filter.Value(); q != "" {
		return fmt.Sprintf("filter %q %s  ", q, m.matchCount())
	}
	return ""
}

func (m Model) matchCount() string {
	n := countMatches(m.doc().tree.matched)
	if n == 1 {
		return "1 match"
	}
	return fmt.Sprintf("%d matches", n)
}

// scroll keeps the persisted pane offsets tracking the selection, so
// consecutive frames scroll line by line instead of re-deriving a window
// from scratch (which pinned the selection to an edge).
func (m *Model) scroll() {
	t := m.doc().tree
	h := m.treeHeight()
	m.treeOffset = clampOffset(m.treeOffset, t.selected, len(t.rows), h)
	if m.focus == focusRaw {
		d := m.doc()
		if ranges := d.raw.highlight(d.selectedSpan()); len(ranges) > 0 {
			m.rawOffset = clampOffset(m.rawOffset, firstLine(ranges), len(d.raw.lines), h)
		} else {
			m.rawOffset = min(m.rawOffset, max(len(d.raw.lines)-h, 0))
		}
	}
}

// clampOffset scrolls offset the minimum distance that brings target into
// a window of h rows, bounded to the content.
func clampOffset(offset, target, total, h int) int {
	if target < offset {
		offset = target
	}
	if target >= offset+h {
		offset = target - h + 1
	}
	offset = min(offset, max(total-h, 0))
	return max(offset, 0)
}

// fit truncates a line to width with an ellipsis, or pads it to width, so
// every rendered line is exactly width cells and nothing wraps.
func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) > width {
		return ansi.Truncate(s, width, "…")
	}
	return s + strings.Repeat(" ", width-lipgloss.Width(s))
}
