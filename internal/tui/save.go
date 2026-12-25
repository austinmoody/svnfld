package tui

import (
	"bytes"
	"errors"
	"net"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// sendingNotice explains why a key was refused while a send is in flight.
const sendingNotice = "sending — wait for the acknowledgement"

// requestQuit is q: quit immediately when nothing is dirty, otherwise open
// the unsaved-changes guard.
func (m *Model) requestQuit() tea.Cmd {
	if m.sending {
		m.notice = sendingNotice
		return nil
	}
	if !m.anyDirty() {
		m.quitting = true
		return tea.Quit
	}
	m.prevFocus = m.focus
	m.focus = focusQuitGuard
	return nil
}

// anyDirty reports whether any document has unsaved changes.
func (m *Model) anyDirty() bool {
	for _, d := range m.docs {
		if d.dirty {
			return true
		}
	}
	return false
}

// handleGuardKey handles the unsaved-changes guard: save, discard, or cancel.
func (m Model) handleGuardKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.ForceQuit), key.Matches(msg, keys.GuardDiscard):
		m.quitting = true
		return m, tea.Quit
	case key.Matches(msg, keys.GuardSave):
		// Save acts on the dirty document, which may not be the one on
		// screen (q can be pressed while viewing an ACK).
		if !m.doc().dirty {
			for i, d := range m.docs {
				if d.dirty {
					m.switchDoc(i)
					break
				}
			}
		}
		cmd := m.startSave(true)
		return m, cmd
	case key.Matches(msg, keys.Cancel):
		m.focus = m.prevFocus
		return m, nil
	}
	return m, nil
}

// startSave is w: save in place when that is safe, otherwise prompt for a
// path. quitAfter makes a successful save quit — the guard's save choice.
func (m *Model) startSave(quitAfter bool) tea.Cmd {
	d := m.doc()
	if ok, prefix, suffix := m.inPlaceSafe(d); ok {
		out := make([]byte, 0, len(prefix)+len(d.msg.Source)+len(suffix))
		out = append(out, prefix...)
		out = append(out, d.msg.Source...)
		out = append(out, suffix...)
		m.leaveGuard()
		if err := writeFileAtomic(d.filename, out); err != nil {
			m.notice = "save failed: " + err.Error()
			var re *replaceError
			if errors.As(err, &re) {
				// The file is writable but could not be replaced safely:
				// offer another path, keeping the quit guard's choice.
				m.quitAfterSave = quitAfter
				m.openPrompt(promptSavePath, "save to: ", "")
				return textinput.Blink
			}
			return nil
		}
		d.dirty = false
		// The file now holds exactly this source (inside its affixes), so
		// the next in-place save must compare against what was just
		// written, not against what was originally opened.
		d.openedSource = d.msg.Source
		return m.afterSave(d.filename, quitAfter)
	}
	m.quitAfterSave = quitAfter
	m.openPrompt(promptSavePath, "save to: ", "")
	return textinput.Blink
}

// leaveGuard returns from the quit guard to the view it was raised over;
// from any other state it changes nothing.
func (m *Model) leaveGuard() {
	if m.focus == focusQuitGuard {
		m.focus = m.prevFocus
	}
}

// afterSave reports a successful save and, when the save came from the quit
// guard, quits — unless another document still has unsaved edits, in which
// case it shows that document instead so nothing is discarded under a save.
func (m *Model) afterSave(name string, quitAfter bool) tea.Cmd {
	m.notice = "saved " + name
	if !quitAfter {
		return nil
	}
	for i, d := range m.docs {
		if d.dirty {
			m.switchDoc(i)
			m.notice = "saved " + name + " — this document still has unsaved changes; q again to save or discard them"
			return nil
		}
	}
	m.quitting = true
	return tea.Quit
}

// inPlaceSafe decides whether w may overwrite the document's source file:
// the document is the single input message, and the file on disk still
// holds exactly what the viewer last read or wrote — no MLLP framing, and
// byte-equal to openedSource once the whitespace intake trims is set
// aside. The whitespace affixes are returned so the save can preserve them.
func (m *Model) inPlaceSafe(d *document) (ok bool, prefix, suffix []byte) {
	if d.ackOf >= 0 || d.filename == "" || m.inputDocs != 1 {
		return false, nil, nil
	}
	b, err := os.ReadFile(d.filename)
	if err != nil {
		return false, nil, nil
	}
	if bytes.IndexByte(b, 0x0B) >= 0 || bytes.Contains(b, []byte{0x1C, 0x0D}) {
		return false, nil, nil
	}
	const ws = " \t\r\n"
	start := len(b) - len(bytes.TrimLeft(b, ws))
	end := len(bytes.TrimRight(b, ws))
	if end < start {
		end = start // an all-whitespace file
	}
	if !bytes.Equal(b[start:end], d.openedSource) {
		return false, nil, nil
	}
	return true, b[:start], b[end:]
}

// openPrompt opens the shared prompt input for a kind of question,
// remembering the view (tree or raw) to return to. Opened from the quit
// guard, that view is the one the guard was raised over.
func (m *Model) openPrompt(kind promptKind, label, prefill string) {
	if m.focus != focusQuitGuard {
		m.prevFocus = m.focus
	}
	m.promptKind = kind
	m.prompt.Prompt = label
	m.prompt.SetValue(prefill)
	m.prompt.CursorEnd()
	m.prompt.Focus()
	m.focus = focusPrompt
}

// closePrompt leaves the prompt state for the view it was opened from.
func (m *Model) closePrompt() {
	m.prompt.Blur()
	m.prompt.SetValue("")
	m.prompt.Prompt = ""
	m.quitAfterSave = false
	m.focus = m.prevFocus
}

// handlePromptKey handles keys while a save-path or send-target prompt is
// open.
func (m Model) handlePromptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.ForceQuit):
		m.quitting = true
		return m, tea.Quit
	case key.Matches(msg, keys.Cancel):
		m.closePrompt()
		return m, nil
	case key.Matches(msg, keys.Accept):
		cmd := m.confirmPrompt()
		return m, cmd
	}
	var cmd tea.Cmd
	m.prompt, cmd = m.prompt.Update(msg)
	return m, cmd
}

// confirmPrompt acts on the prompt's value. A rejected value keeps the
// prompt open with a notice, so it can be corrected or cancelled.
func (m *Model) confirmPrompt() tea.Cmd {
	value := strings.TrimSpace(m.prompt.Value())
	switch m.promptKind {
	case promptSavePath:
		if value == "" {
			m.notice = "enter a path"
			return nil
		}
		d := m.doc()
		if err := writeFileAtomic(value, d.msg.Source); err != nil {
			m.notice = "save failed: " + err.Error()
			return nil
		}
		d.dirty = false
		quit := m.quitAfterSave
		m.closePrompt()
		return m.afterSave(value, quit)
	case promptSendTarget:
		if _, port, err := net.SplitHostPort(value); err != nil || port == "" {
			m.notice = "target must be host:port"
			return nil
		}
		m.lastTarget = value
		m.sending = true
		m.sendingFrom = m.current
		m.closePrompt()
		return m.sendCmd(value)
	}
	return nil
}
