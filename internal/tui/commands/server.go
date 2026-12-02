package commands

import (
	"sort"

	tea "github.com/charmbracelet/bubbletea"
)

// ServerListHandler handles the server list command.
func ServerListHandler(ctx *Context) tea.Cmd {
	return func() tea.Msg {
		servers := ctx.App.GetServerNames()
		if len(servers) == 0 {
			return CommandCompletedMsg{
				Command: "mcp",
				Success: true,
				Message: "No servers configured",
			}
		}

		sort.Strings(servers)

		return ServerListMsg{
			Servers: servers,
		}
	}
}

// ServerListMsg contains the list of servers.
type ServerListMsg struct {
	Servers []string
}
