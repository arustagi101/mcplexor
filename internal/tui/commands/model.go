package commands

import (
	tea "github.com/charmbracelet/bubbletea"
)

// ModelHandler handles the model command
func ModelHandler(ctx *Context) tea.Cmd {
	return func() tea.Msg {
		return CommandStartedMsg{Command: "model"}
	}
}
