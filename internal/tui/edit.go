package tui

import (
	"errors"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/austinmoody/svnfld/hl7"
)

// enterOnSelection dispatches Enter in the tree. A node with real children
// keeps its toggle behaviour; a virtual node and a delimiter-defining field
// are refused with an explanation; any other node — present-but-empty
// included — opens the inline editor over its span. The command is non-nil
// when the editor opened.
func (m *Model) enterOnSelection() tea.Cmd {
	d := m.doc()
	i := d.tree.selectedNode()
	if i < 0 {
		return nil
	}
	n := &d.tree.tree.nodes[i]
	for _, c := range n.children {
		if !d.tree.tree.nodes[c].virtual {
			// A composite in the message: Enter still expands or collapses.
			d.tree.toggle()
			return nil
		}
	}
	if n.virtual {
		m.notice = "not present in the message — structural editing is a later change"
		return nil
	}
	if m.sending {
		m.notice = sendingNotice
		return nil
	}
	value := d.msg.Value(n.span)
	// Dry run: only a delimiter-defining field blocks the editor from
	// opening. An unencodable current value (e.g. a \X0D\ escape decoding
	// to a literal CR) still opens — the user may be fixing exactly that —
	// and is enforced at confirm.
	if _, err := d.msg.SetValue(n.span, value); errors.Is(err, hl7.ErrEditDelimiterField) {
		m.notice = "defines the message's delimiters — not editable"
		return nil
	}
	m.editSpan = n.span
	m.editPath = d.tree.tree.pathString(i)
	m.editOrig = value
	m.prompt.Prompt = ""
	m.prompt.SetValue(value)
	m.prompt.CursorEnd()
	m.focus = focusEdit
	return m.prompt.Focus()
}

// handleEditKey handles keys while the inline editor is open.
func (m Model) handleEditKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.ForceQuit):
		m.quitting = true
		return m, tea.Quit
	case key.Matches(msg, keys.Accept):
		m.confirmEdit()
		return m, nil
	case key.Matches(msg, keys.Cancel):
		m.closeEditor()
		return m, nil
	}
	var cmd tea.Cmd
	m.prompt, cmd = m.prompt.Update(msg)
	return m, cmd
}

// confirmEdit builds and commits the value edit. An unchanged value is a
// no-op; a refused value keeps the editor open with the error shown.
func (m *Model) confirmEdit() {
	d := m.doc()
	text := m.prompt.Value()
	if text == m.editOrig {
		m.closeEditor()
		return
	}
	edit, err := d.msg.SetValue(m.editSpan, text)
	if err != nil {
		m.notice = err.Error()
		return // the editor stays open so the value can be corrected
	}
	committed, err := d.msg.Commit(edit)
	if err != nil {
		m.notice = err.Error()
		return
	}
	d.commit(committed, m.filter.Value())
	m.closeEditor()
}

// closeEditor leaves the editor without further changes.
func (m *Model) closeEditor() {
	m.prompt.Blur()
	m.prompt.SetValue("")
	m.editSpan = hl7.Span{}
	m.editPath = ""
	m.editOrig = ""
	m.focus = focusTree
}

// editPane renders the inline editor in place of the detail pane.
func (m Model) editPane() string {
	w, h := m.detailWidth(), m.detailHeight()
	lines := []string{
		titleStyle.Render("Edit " + m.editPath),
		"",
		m.prompt.View(),
	}
	if m.notice != "" {
		lines = append(lines, "", noticeStyle.Render(m.notice))
	}
	out := make([]string, 0, h)
	for _, l := range lines {
		if len(out) == h {
			break
		}
		out = append(out, fit(l, w))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return strings.Join(out, "\n")
}
