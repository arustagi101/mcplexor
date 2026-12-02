package commands

import (
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ServerListHandler handles the server list command
func ServerListHandler(ctx *Context) tea.Cmd {
	return func() tea.Msg {
		servers := ctx.App.GetServerNames()
		if len(servers) == 0 {
			return CommandCompletedMsg{
				Command: "server list",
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

// ServerListMsg contains the list of servers
type ServerListMsg struct {
	Servers []string
}

// serverActionFunc defines the signature for server action functions
type serverActionFunc func(*Context, string) error

// serverActionHandler is a helper that handles common server action logic
// command should be in format "server <verb>" (e.g., "server start")
func serverActionHandler(command string, action serverActionFunc) func(*Context) tea.Cmd {
	// Extract verb safely - handles "server start" -> "started", etc.
	verb := "processed"
	if parts := strings.SplitN(command, " ", 2); len(parts) == 2 {
		verb = parts[1] + "ed" // start -> started, stop -> stopped, restart -> restarted
	}

	return func(ctx *Context) tea.Cmd {
		return func() tea.Msg {
			if len(ctx.Args) == 0 {
				return CommandErrorMsg{
					Command: command,
					Error:   ErrServerNameRequired,
				}
			}

			serverName := ctx.Args[0]
			if err := action(ctx, serverName); err != nil {
				return CommandErrorMsg{
					Command: command,
					Error:   err,
				}
			}

			return CommandCompletedMsg{
				Command: command,
				Success: true,
				Message: "Server '" + serverName + "' " + verb + " successfully",
			}
		}
	}
}

// ServerStartHandler handles the server start command
var ServerStartHandler = serverActionHandler("server start", func(ctx *Context, serverName string) error {
	return ctx.App.StartServer(serverName)
})

// ServerStopHandler handles the server stop command
var ServerStopHandler = serverActionHandler("server stop", func(ctx *Context, serverName string) error {
	return ctx.App.StopServer(serverName)
})

// ServerRestartHandler handles the server restart command
var ServerRestartHandler = serverActionHandler("server restart", func(ctx *Context, serverName string) error {
	return ctx.App.RestartServer(serverName)
})

// ServerLogsHandler handles the server logs command
func ServerLogsHandler(ctx *Context) tea.Cmd {
	return func() tea.Msg {
		if len(ctx.Args) == 0 {
			return CommandErrorMsg{
				Command: "server logs",
				Error:   ErrServerNameRequired,
			}
		}

		// For now, just return a message indicating logs viewing is not yet implemented
		return CommandCompletedMsg{
			Command: "server logs",
			Success: true,
			Message: "Logs viewing coming soon",
		}
	}
}

// Custom errors for server commands
type serverError string

func (e serverError) Error() string { return string(e) }

const (
	ErrServerNameRequired = serverError("Server name is required")
	ErrServerNotFound     = serverError("Server not found")
	ErrServerNotRunning   = serverError("Server is not running")
	ErrServerAlreadyRun   = serverError("Server is already running")
)
