package tui

import (
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/arustagi101/mcplexor/internal/app"
	"github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/arustagi101/mcplexor/internal/tui/commands"
)

// ViewState represents the current view state.
type ViewState int

const (
	ViewMain ViewState = iota
	ViewModelConfig
	ViewHelp
	ViewServerList
)

// Model is the main TUI model.
type Model struct {
	app *app.App

	viewState       ViewState
	width           int
	height          int
	ready           bool
	quitting        bool
	showCommandMenu bool

	commandInput    textinput.Model
	commandRegistry *commands.Registry
	suggestions     []*commands.Command
	selectedIdx     int

	// Model setup state (backend picker + ollama config)
	modelStep          int // 0: backend picker, 1: ollama URL, 2: ollama model
	modelBackendChoice int // 0: Ollama, 1: Local Search
	ollamaInputs       []textinput.Model
	spinner            spinner.Model

	statusMessage string
	errorMessage  string

	loading        bool
	loadingMessage string

	servers          []string
	selectedServer   int
	serverListOffset int
	showToolNames    bool
}

// NewModel creates a new TUI model.
func NewModel(a *app.App) *Model {
	cfg := a.GetConfig()

	cmdInput := textinput.New()
	cmdInput.Placeholder = "Type a command..."
	cmdInput.CharLimit = 100
	cmdInput.Width = 50
	cmdInput.Prompt = ""

	ollamaURLInput := textinput.New()
	ollamaURLInput.Placeholder = "http://localhost:11434"
	ollamaURLInput.CharLimit = 200
	ollamaURLInput.Width = 60
	ollamaURLInput.SetValue(cfg.GetOllamaURL())

	ollamaModelInput := textinput.New()
	ollamaModelInput.Placeholder = "qwen3:8b"
	ollamaModelInput.CharLimit = 100
	ollamaModelInput.Width = 60
	if cfg.Settings != nil && cfg.Settings.Search != nil && cfg.Settings.Search.Ollama != nil && cfg.Settings.Search.Ollama.Model != "" {
		ollamaModelInput.SetValue(cfg.Settings.Search.Ollama.Model)
	}

	sp := spinner.New()
	sp.Spinner = spinner.Dot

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

// Init initializes the model (alt-screen is already configured via tea.WithAltScreen in main).
func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		m.startServersAsync(),
	)
}

type serversStartedMsg struct {
	err error
}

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
	url, err := m.app.Manager.GetServerURL(name)
	if err != nil {
		return err
	}

	cfg := m.app.GetConfig()
	var clientID string
	if serverCfg := cfg.McpServers[name]; serverCfg != nil {
		clientID = serverCfg.ClientID
	}

	return server.AuthenticateServer(url, clientID, m.app.Logger)
}

func (m *Model) ReauthenticateServerOAuth(name string) error {
	url, err := m.app.Manager.GetServerURL(name)
	if err != nil {
		return err
	}

	cfg := m.app.GetConfig()
	var clientID string
	if serverCfg := cfg.McpServers[name]; serverCfg != nil {
		clientID = serverCfg.ClientID
	}

	return server.ReauthenticateServer(url, clientID, m.app.Logger)
}

func (m *Model) LogoutServerOAuth(name string) error {
	url, err := m.app.Manager.GetServerURL(name)
	if err != nil {
		return err
	}

	return server.LogoutServer(url, m.app.Logger)
}

func (m *Model) GetConfig() interface{} {
	return m.app.GetConfig()
}

func (m *Model) SaveConfig() error {
	return m.app.SaveConfig()
}

func (m *Model) createCommandContext(args []string) *commands.Context {
	return &commands.Context{
		Args: args,
		App:  m,
	}
}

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

func (m *Model) resetModelSetup() {
	cfg := m.app.GetConfig()
	m.modelStep = 0
	m.modelBackendChoice = 0
	for i := range m.ollamaInputs {
		m.ollamaInputs[i].Reset()
	}
	m.ollamaInputs[0].SetValue(cfg.GetOllamaURL())
	if cfg.Settings != nil && cfg.Settings.Search != nil && cfg.Settings.Search.Ollama != nil && cfg.Settings.Search.Ollama.Model != "" {
		m.ollamaInputs[1].SetValue(cfg.Settings.Search.Ollama.Model)
	}
}

func parseCommand(input string) (string, []string) {
	parts := strings.Fields(input)
	if len(parts) == 0 {
		return "", nil
	}
	return parts[0], parts[1:]
}
