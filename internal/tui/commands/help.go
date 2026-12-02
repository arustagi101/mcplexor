package commands

import tea "github.com/charmbracelet/bubbletea"

// HelpHandler handles the help command
func HelpHandler(ctx *Context) tea.Cmd {
	return func() tea.Msg {
		return HelpMsg{}
	}
}

// HelpMsg signals to show the help screen
type HelpMsg struct{}

// QuitHandler handles the quit command
func QuitHandler(ctx *Context) tea.Cmd {
	return func() tea.Msg {
		return QuitMsg{}
	}
}

// QuitMsg signals to quit the application
type QuitMsg struct{}
