package tui

import "github.com/charmbracelet/lipgloss"

// Styles are deliberately plain: attributes only, no colours, so the viewer
// reads the same on any terminal theme.
var (
	statusStyle    = lipgloss.NewStyle().Bold(true).Reverse(true)
	footerStyle    = lipgloss.NewStyle().Faint(true)
	selectedStyle  = lipgloss.NewStyle().Reverse(true)
	labelStyle     = lipgloss.NewStyle().Bold(true)
	nameStyle      = lipgloss.NewStyle().Faint(true)
	virtualStyle   = lipgloss.NewStyle().Faint(true)
	highlightStyle = lipgloss.NewStyle().Reverse(true)
	titleStyle     = lipgloss.NewStyle().Bold(true).Underline(true)
	borderStyle    = lipgloss.NewStyle().Faint(true)
	noticeStyle    = lipgloss.NewStyle().Bold(true)
)
