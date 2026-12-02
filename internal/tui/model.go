package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/arustagi101/mcplexor/internal/app"
	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/arustagi101/mcplexor/internal/tui/commands"
)

// ViewState represents the current view state
type ViewState int

const (
	ViewMain ViewState = iota
	ViewModelConfig
	ViewHelp
	ViewServerList
	ViewServerLogs
)

// Model is the main TUI model
type Model struct {
	// App context
	app *app.App

	// UI state
	viewState       ViewState
	width           int
	height          int
	ready           bool
	quitting        bool
	showCommandMenu bool

	// Command palette
	commandInput    textinput.Model
	commandRegistry *commands.Registry
	suggestions     []*commands.Command
	selectedIdx     int

	// Model setup state (backend picker + ollama config)
	modelStep          int // 0: backend picker, 1: ollama URL, 2: ollama model
	modelBackendChoice int // 0: Ollama, 1: Local Search
	ollamaInputs       []textinput.Model
	spinner            spinner.Model

	// Messages
	statusMessage string
	errorMessage  string

	// Loading state
	loading        bool
	loadingMessage string

	// Server list
	servers          []string
	selectedServer   int
	serverListOffset int
	showToolNames    bool // Show tool names for selected server
}

// NewModel creates a new TUI model
func NewModel(a *app.App) *Model {
	// Command input
	cmdInput := textinput.New()
	cmdInput.Placeholder = "Type a command..."
	cmdInput.CharLimit = 100
	cmdInput.Width = 50
	cmdInput.Prompt = ""

	// Ollama URL input
	ollamaURLInput := textinput.New()
	ollamaURLInput.Placeholder = "http://localhost:11434"
	ollamaURLInput.CharLimit = 200
	ollamaURLInput.Width = 60
	ollamaURLInput.SetValue(a.Config.GetOllamaURL())

	// Ollama model input
	ollamaModelInput := textinput.New()
	ollamaModelInput.Placeholder = "qwen3:8b"
	ollamaModelInput.CharLimit = 100
	ollamaModelInput.Width = 60
	if a.Config.Settings != nil && a.Config.Settings.Search != nil && a.Config.Settings.Search.Ollama != nil && a.Config.Settings.Search.Ollama.Model != "" {
		ollamaModelInput.SetValue(a.Config.Settings.Search.Ollama.Model)
	}

	// Spinner for loading states
	sp := spinner.New()
	sp.Spinner = spinner.Dot

	// Command registry
	registry := commands.NewRegistry()
	initialSuggestions := registry.List()

	return &Model{
		app:                a,
		viewState:          ViewMain,
		commandInput:       cmdInput,
		commandRegistry:    registry,
		suggestions:        initialSuggestions,
		selectedIdx:        0,
		modelStep:          0,
		modelBackendChoice: 0,
		ollamaInputs:       []textinput.Model{ollamaURLInput, ollamaModelInput},
		spinner:            sp,
		loading:            true,
		loadingMessage:     "Starting MCP servers...",
	}
}

// Init initializes the model
func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		tea.EnterAltScreen,
		m.spinner.Tick,
		m.startServersAsync(),
	)
}

// serversStartedMsg signals that server startup is complete
type serversStartedMsg struct {
	err error
}

// startServersAsync starts servers in the background
func (m *Model) startServersAsync() tea.Cmd {
	return func() tea.Msg {
		err := m.app.StartServers()
		return serversStartedMsg{err: err}
	}
}

// AppInterface implementation for commands.Context

func (m *Model) StartServer(name string) error {
	return m.app.Manager.Start(name)
}

func (m *Model) StopServer(name string) error {
	return m.app.Manager.Stop(name)
}

func (m *Model) RestartServer(name string) error {
	return m.app.Manager.Restart(name)
}

func (m *Model) GetServerNames() []string {
	return m.app.Manager.GetServerNames()
}

func (m *Model) GetServerStatus(name string) (string, error) {
	status := m.app.Manager.GetServerStatus(name)
	return string(status), nil
}

func (m *Model) AuthenticateServerOAuth(name string) error {
	// Get server URL
	url, err := m.app.Manager.GetServerURL(name)
	if err != nil {
		return err
	}

	// Get server config to find ClientID
	serverCfg := m.app.Config.McpServers[name]
	var clientID string
	if serverCfg != nil {
		clientID = serverCfg.ClientID
	}

	// Call OAuth authenticate function
	return server.AuthenticateServer(url, clientID, m.app.Logger)
}

func (m *Model) ReauthenticateServerOAuth(name string) error {
	// Get server URL
	url, err := m.app.Manager.GetServerURL(name)
	if err != nil {
		return err
	}

	// Get server config to find ClientID
	serverCfg := m.app.Config.McpServers[name]
	var clientID string
	if serverCfg != nil {
		clientID = serverCfg.ClientID
	}

	// Call OAuth reauthenticate function
	return server.ReauthenticateServer(url, clientID, m.app.Logger)
}

func (m *Model) LogoutServerOAuth(name string) error {
	// Get server URL
	url, err := m.app.Manager.GetServerURL(name)
	if err != nil {
		return err
	}

	// Call OAuth logout function
	return server.LogoutServer(url, m.app.Logger)
}

func (m *Model) GetConfig() interface{} {
	return m.app.Config
}

func (m *Model) SaveConfig() error {
	loader := config.NewFileLoader()
	return loader.Save(m.app.ConfigPath, m.app.Config)
}

// Helper to create command context
func (m *Model) createCommandContext(args []string) *commands.Context {
	return &commands.Context{
		Args: args,
		App:  m,
	}
}

// updateSuggestions updates command suggestions based on input
func (m *Model) updateSuggestions() {
	input := m.commandInput.Value()
	if len(input) == 0 {
		m.suggestions = m.commandRegistry.List()
	} else {
		m.suggestions = m.commandRegistry.Search(input)
	}

	if m.selectedIdx >= len(m.suggestions) {
		m.selectedIdx = 0
	}
}

// resetModelSetup resets the model setup state
func (m *Model) resetModelSetup() {
	m.modelStep = 0
	m.modelBackendChoice = 0
	for i := range m.ollamaInputs {
		m.ollamaInputs[i].Reset()
	}
	m.ollamaInputs[0].SetValue(m.app.Config.GetOllamaURL())
	if m.app.Config.Settings != nil && m.app.Config.Settings.Search != nil && m.app.Config.Settings.Search.Ollama != nil && m.app.Config.Settings.Search.Ollama.Model != "" {
		m.ollamaInputs[1].SetValue(m.app.Config.Settings.Search.Ollama.Model)
	}
}

// parseCommand parses a command string into name and args
func parseCommand(input string) (string, []string) {
	parts := strings.Fields(input)
	if len(parts) == 0 {
		return "", nil
	}

	// Handle multi-word commands like "server start"
	if len(parts) >= 2 {
		twoWord := parts[0] + " " + parts[1]
		// Check if it's a two-word command
		if parts[0] == "server" {
			return twoWord, parts[2:]
		}
	}

	return parts[0], parts[1:]
}
