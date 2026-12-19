package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/key"
)

// keyMap is the single source of bindings: the footer and the help overlay
// both render from it, so a key is documented exactly where it is bound.
type keyMap struct {
	Up, Down, Left, Right, Toggle, Top, Bottom, PageUp, PageDown key.Binding
	Filter, Empty, Raw, Version, Diagnostics, Help, Quit         key.Binding
	Accept, Cancel, DetailDown, DetailUp, ForceQuit, Save, Send  key.Binding
	GuardSave, GuardDiscard, NextDoc, PrevDoc, Close, Back       key.Binding
}

var keys = keyMap{
	Up:           key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:         key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	Left:         key.NewBinding(key.WithKeys("left", "h"), key.WithHelp("←/h", "collapse / parent")),
	Right:        key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("→/l", "expand")),
	Toggle:       key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "edit leaf / expand")),
	Top:          key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("home/g", "first")),
	Bottom:       key.NewBinding(key.WithKeys("end", "G"), key.WithHelp("end/G", "last")),
	PageUp:       key.NewBinding(key.WithKeys("pgup", "ctrl+b"), key.WithHelp("pgup", "page up")),
	PageDown:     key.NewBinding(key.WithKeys("pgdown", "ctrl+f"), key.WithHelp("pgdn", "page down")),
	Filter:       key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
	Empty:        key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "empty")),
	Raw:          key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "raw")),
	Version:      key.NewBinding(key.WithKeys("v"), key.WithHelp("v", "version")),
	Diagnostics:  key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "diags")),
	Help:         key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
	Quit:         key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
	Accept:       key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "apply")),
	Cancel:       key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear")),
	DetailDown:   key.NewBinding(key.WithKeys("ctrl+n"), key.WithHelp("ctrl+n", "detail down")),
	DetailUp:     key.NewBinding(key.WithKeys("ctrl+p"), key.WithHelp("ctrl+p", "detail up")),
	ForceQuit:    key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "force quit")),
	Save:         key.NewBinding(key.WithKeys("w"), key.WithHelp("w", "save")),
	Send:         key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "send")),
	GuardSave:    key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "save")),
	GuardDiscard: key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "discard")),
	NextDoc:      key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next message")),
	PrevDoc:      key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous message")),
	Close:        key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "close ACK")),
	// Back is Esc's meaning on an acknowledgement; the binding itself is
	// Cancel, this is its footer label.
	Back: key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
}

// footerBindings are the keys shown in the footer for the tree view, in
// order; navigation is implied and listed in help.
func (k keyMap) footerBindings() []key.Binding {
	return []key.Binding{k.Filter, k.Empty, k.Raw, k.Version, k.Save, k.Send, k.Diagnostics, k.Help, k.Quit}
}

// ackFooterBindings are the footer keys while an acknowledgement is showing:
// the ways back and out come first, since that is what an ACK is for.
func (k keyMap) ackFooterBindings() []key.Binding {
	return []key.Binding{k.Back, k.Close, k.NextDoc, k.Filter, k.Raw, k.Save, k.Help, k.Quit}
}

// editorFooterBindings are the footer keys while the inline editor is open.
func (k keyMap) editorFooterBindings() []key.Binding {
	return []key.Binding{
		key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "confirm")),
		key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
	}
}

// promptFooterBindings are the footer keys while a path or target prompt is
// open.
func (k keyMap) promptFooterBindings() []key.Binding {
	return []key.Binding{
		key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "confirm")),
		key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
	}
}

// guardFooterBindings are the footer keys while the unsaved-changes guard is
// showing.
func (k keyMap) guardFooterBindings() []key.Binding {
	return []key.Binding{k.GuardSave, k.GuardDiscard,
		key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))}
}

// rawFooterBindings are the footer keys while the raw view is showing.
func (k keyMap) rawFooterBindings() []key.Binding {
	return []key.Binding{k.Raw, k.Up, k.Down, k.Version, k.Help, k.Quit}
}

// helpBindings is every binding, for the ? overlay.
func (k keyMap) helpBindings() []key.Binding {
	return []key.Binding{
		k.Up, k.Down, k.Left, k.Right, k.Toggle, k.Top, k.Bottom, k.PageUp, k.PageDown,
		k.DetailDown, k.DetailUp, k.NextDoc, k.PrevDoc, k.Close,
		k.Filter, k.Accept, k.Cancel, k.Empty, k.Raw, k.Version, k.Save, k.Send,
		k.Diagnostics, k.Help, k.Quit, k.ForceQuit,
	}
}

// renderBindings joins bindings as "key description" pairs on one line.
func renderBindings(bindings []key.Binding) string {
	parts := make([]string, 0, len(bindings))
	for _, b := range bindings {
		h := b.Help()
		parts = append(parts, h.Key+" "+h.Desc)
	}
	return strings.Join(parts, "  ")
}

// helpText lists every binding, one per line.
func helpText() string {
	var sb strings.Builder
	for _, b := range keys.helpBindings() {
		h := b.Help()
		sb.WriteString(padRight(h.Key, 12))
		sb.WriteString(h.Desc)
		sb.WriteByte('\n')
	}
	return sb.String()
}

func padRight(s string, n int) string {
	for len([]rune(s)) < n {
		s += " "
	}
	return s
}
