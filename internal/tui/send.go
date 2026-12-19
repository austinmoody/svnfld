package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/austinmoody/svnfld/hl7"
	"github.com/austinmoody/svnfld/hl7/mllp"
)

// sendResultMsg is the outcome of an MLLP send, delivered to Update by the
// send command.
type sendResultMsg struct {
	target string
	ack    *hl7.Message
	err    error
}

// openSendPrompt opens the target prompt pre-filled with the session's last
// target. Nothing is persisted to disk (§10 decision, recorded in tui/send).
func (m *Model) openSendPrompt() {
	m.openPrompt(promptSendTarget, "send to: ", m.lastTarget)
}

// sendCmd sends the current message's source bytes over plain MLLP in the
// background and delivers the result to Update.
func (m *Model) sendCmd(target string) tea.Cmd {
	source := m.doc().msg.Source
	client := mllp.Client{Addr: target, Timeout: m.sendTimeout}
	return func() tea.Msg {
		ack, err := mllp.Send(context.Background(), client, source)
		return sendResultMsg{target: target, ack: ack, err: err}
	}
}

// finishSend handles the send outcome: a failure is a notice and nothing
// else changes; an acknowledgement becomes a new document the viewer
// switches to.
func (m *Model) finishSend(res sendResultMsg) {
	m.sending = false
	if res.err != nil {
		m.notice = "send to " + res.target + " failed: " + res.err.Error()
		return
	}
	doc := newDocument(res.ack, "", "")
	doc.ackOf = m.sendingFrom // not m.current: the user may have moved on mid-send
	doc.ackResult = mllp.Classify(res.ack)
	m.docs = append(m.docs, doc)
	m.switchDoc(len(m.docs) - 1)
	m.notice = "acknowledgement " + doc.ackResult.Class.String()
}

// switchDoc shows another document. Each document keeps its own tree state
// (selection, expansion, empty-field toggle), so switching away and back
// finds it as it was left. Any applied filter is cleared first — the filter
// input is model-level while match state is per-document, and a stale query
// must not display over a document it was never applied to.
func (m *Model) switchDoc(i int) {
	if i == m.current {
		return
	}
	if m.filter.Value() != "" {
		m.clearFilter()
	}
	// A switch can arrive from a send result while the filter input is
	// open; leave that state rather than strand a blurred input that eats
	// keys until Enter or Esc.
	if m.focus == focusFilter {
		m.filter.Blur()
		m.focus = focusTree
	}
	m.showDoc(i)
}

// showDoc makes docs[i] current and resets the per-view scroll state.
func (m *Model) showDoc(i int) {
	m.filterSnapshot = nil
	m.current = i
	m.treeOffset = 0
	m.rawOffset = 0
	m.overlayOffset = 0
	m.detailNode = -2
}

// closeDoc is x: drop the current acknowledgement from the list and return
// to the message it acknowledged. Only acknowledgements close — closing an
// input message raises the unsaved-edits and empty-viewer questions that
// belong with a real message list — and nothing closes while a send is in
// flight, since its result is about to be attached by index.
func (m *Model) closeDoc() {
	d := m.doc()
	if d.ackOf < 0 {
		m.notice = "only acknowledgements can be closed — this is an input message"
		return
	}
	if m.sending {
		m.notice = sendingNotice
		return
	}
	// The filter belongs to the closing document; clear it while that
	// document is still current, so the snapshot restores the right tree.
	if m.filter.Value() != "" {
		m.clearFilter()
	}
	i, target := m.current, d.ackOf
	m.docs = append(m.docs[:i], m.docs[i+1:]...)
	// Re-point every other acknowledgement's origin past the gap. One that
	// acknowledged the closed document (an ACK of an ACK) collapses onto
	// the closed document's own origin, so Esc still leads somewhere real.
	for _, other := range m.docs {
		switch {
		case other.ackOf == i:
			other.ackOf = target
		case other.ackOf > i:
			other.ackOf--
		}
	}
	// An acknowledgement always follows its origin in the list, so the
	// target's index is unaffected by the removal.
	m.showDoc(target)
}
