package commands

import (
	"sort"

	tea "github.com/charmbracelet/bubbletea"
)

// Command represents a CLI command
type Command struct {
	Name        string
	Description string
	Args        []Arg
	Handler     HandlerFunc
	Hidden      bool // If true, not shown in list/search
	Order       int  // Sort order (lower is higher priority)
}

// Arg represents a command argument
type Arg struct {
	Name        string
	Description string
	Required    bool
}

// HandlerFunc is the function type for command handlers
type HandlerFunc func(ctx *Context) tea.Cmd

// Context provides command execution context
type Context struct {
	Args []string     // Parsed arguments
	App  AppInterface // Reference to app for accessing services
}

// AppInterface defines what commands can access from the app
type AppInterface interface {
	// Servers
	StartServer(name string) error
	StopServer(name string) error
	RestartServer(name string) error
	GetServerNames() []string
	GetServerStatus(name string) (string, error)

	// Config
	GetConfig() interface{}
	SaveConfig() error
}

// Result messages for command completion
type CommandStartedMsg struct {
	Command string
}

type CommandCompletedMsg struct {
	Command string
	Success bool
	Message string
	Data    interface{}
}

type CommandErrorMsg struct {
	Command string
	Error   error
}

type CommandProgressMsg struct {
	Command string
	Step    string
	Done    bool
}

// CommandLoadingMsg signals that a command is loading/processing
type CommandLoadingMsg struct {
	Command string
	Message string // What is being loaded (e.g., "Refreshing tools...")
}

// Registry holds all available commands
type Registry struct {
	commands map[string]*Command
}

// NewRegistry creates a new command registry
func NewRegistry() *Registry {
	r := &Registry{
		commands: make(map[string]*Command),
	}
	r.registerDefaults()
	return r
}

// Register adds a command to the registry
func (r *Registry) Register(cmd *Command) {
	r.commands[cmd.Name] = cmd
}

// Get returns a command by name
func (r *Registry) Get(name string) (*Command, bool) {
	cmd, ok := r.commands[name]
	return cmd, ok
}

// List returns all visible commands sorted by order then name
func (r *Registry) List() []*Command {
	cmds := make([]*Command, 0, len(r.commands))
	for _, cmd := range r.commands {
		if !cmd.Hidden {
			cmds = append(cmds, cmd)
		}
	}
	sort.Slice(cmds, func(i, j int) bool {
		if cmds[i].Order != cmds[j].Order {
			return cmds[i].Order < cmds[j].Order
		}
		return cmds[i].Name < cmds[j].Name
	})
	return cmds
}

// Search filters visible commands by prefix, returns sorted results
func (r *Registry) Search(prefix string) []*Command {
	matches := make([]*Command, 0)
	for name, cmd := range r.commands {
		if cmd.Hidden {
			continue
		}
		if len(prefix) == 0 || matchPrefix(name, prefix) {
			matches = append(matches, cmd)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Order != matches[j].Order {
			return matches[i].Order < matches[j].Order
		}
		return matches[i].Name < matches[j].Name
	})
	return matches
}

// matchPrefix checks if name starts with or contains prefix
func matchPrefix(name, prefix string) bool {
	if len(prefix) > len(name) {
		return false
	}
	// Simple prefix match
	for i := 0; i < len(prefix); i++ {
		if name[i] != prefix[i] {
			return false
		}
	}
	return true
}

// registerDefaults registers all default commands
func (r *Registry) registerDefaults() {
	// MCP - combined servers and tools view
	r.Register(&Command{
		Name:        "mcp",
		Description: "Manage MCP servers and view tools",
		Handler:     ServerListHandler,
		Order:       1,
	})

	// Model
	r.Register(&Command{
		Name:        "model",
		Description: "Configure search backend",
		Handler:     ModelHandler,
		Order:       2,
	})

	// Help
	r.Register(&Command{
		Name:        "help",
		Description: "Show help documentation",
		Handler:     HelpHandler,
		Order:       9,
	})

	// Quit (Hidden)
	r.Register(&Command{
		Name:        "quit",
		Description: "Exit the application",
		Handler:     QuitHandler,
		Hidden:      true,
		Order:       10,
	})

	// Exit (Visible)
	r.Register(&Command{
		Name:        "exit",
		Description: "Exit the application",
		Handler:     QuitHandler,
		Order:       10,
	})
}
