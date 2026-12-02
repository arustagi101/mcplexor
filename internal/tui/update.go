package tui

import (
	"context"
	"fmt"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/arustagi101/mcplexor/internal/tui/commands"
)

// Update handles messages and updates the model
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		return m, nil

	case tea.KeyMsg:
		return m.handleKeyPress(msg)

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	// Command messages
	case commands.CommandStartedMsg:
		return m.handleCommandStarted(msg)

	case commands.CommandCompletedMsg:
		return m.handleCommandCompleted(msg)

	case commands.CommandErrorMsg:
		return m.handleCommandError(msg)

	case commands.CommandProgressMsg:
		return m.handleCommandProgress(msg)

	case commands.CommandLoadingMsg:
		m.loading = true
		m.loadingMessage = msg.Message
		m.statusMessage = ""
		m.errorMessage = ""
		return m, m.spinner.Tick

	case commands.ServerListMsg:
		m.servers = msg.Servers
		m.viewState = ViewServerList
		m.selectedServer = 0
		m.serverListOffset = 0
		return m, nil

	case commands.HelpMsg:
		m.viewState = ViewHelp
		return m, nil

	case commands.QuitMsg:
		m.quitting = true
		return m, tea.Quit

	// Server startup completed
	case serversStartedMsg:
		m.loading = false
		m.loadingMessage = ""
		if msg.err != nil {
			m.errorMessage = "Some servers failed to start"
		} else {
			// Count running servers for status
			runningCount := 0
			for _, name := range m.GetServerNames() {
				status, _ := m.GetServerStatus(name)
				if status == "running" {
					runningCount++
				}
			}
			if runningCount > 0 {
				m.statusMessage = fmt.Sprintf("%d server(s) connected", runningCount)
			}
		}
		return m, nil
	}

	return m, tea.Batch(cmds...)
}

// handleKeyPress handles keyboard input
func (m *Model) handleKeyPress(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Global shortcuts that work everywhere
	switch msg.String() {
	case "ctrl+c", "ctrl+q":
		m.quitting = true
		return m, tea.Quit
	}

	// Handle escape
	if msg.String() == "esc" {
		if m.viewState == ViewModelConfig {
			m.viewState = ViewMain
			m.showCommandMenu = false
			m.resetModelSetup()
			return m, nil
		}
		if m.viewState == ViewHelp || m.viewState == ViewServerList {
			m.viewState = ViewMain
			m.showToolNames = false
			return m, nil
		}
		if m.showCommandMenu {
			m.showCommandMenu = false
			m.commandInput.Reset()
			return m, nil
		}
		return m, nil
	}

	// Handle command menu input
	if m.showCommandMenu {
		switch msg.String() {
		case "up":
			if len(m.suggestions) > 0 {
				m.selectedIdx--
				if m.selectedIdx < 0 {
					m.selectedIdx = len(m.suggestions) - 1
				}
			}
			return m, nil

		case "down":
			if len(m.suggestions) > 0 {
				m.selectedIdx++
				if m.selectedIdx >= len(m.suggestions) {
					m.selectedIdx = 0
				}
			}
			return m, nil

		case "tab":
			// Autocomplete selected suggestion
			if len(m.suggestions) > 0 {
				m.commandInput.SetValue(m.suggestions[m.selectedIdx].Name)
				m.commandInput.CursorEnd()
				m.updateSuggestions()
			}
			return m, nil

		case "enter":
			return m.executeCommand()

		default:
			// Pass key to text input for typing
			var cmd tea.Cmd
			m.commandInput, cmd = m.commandInput.Update(msg)
			m.updateSuggestions()
			return m, cmd
		}
	}

	// Handle model setup input (backend picker + ollama config)
	if m.viewState == ViewModelConfig {
		switch m.modelStep {
		case 0:
			return m.handleModelPickerInput(msg)
		case 1:
			return m.handleOllamaURLInput(msg)
		case 2:
			return m.handleOllamaModelInput(msg)
		}
	}

	// Handle main view shortcuts
	if m.viewState == ViewMain {
		switch msg.String() {
		case "/":
			m.showCommandMenu = true
			m.commandInput.Focus()
			m.updateSuggestions()
			return m, textinput.Blink
		}
	}

	// Handle server list navigation and actions
	if m.viewState == ViewServerList && len(m.servers) > 0 {
		switch msg.String() {
		case "up":
			m.selectedServer--
			if m.selectedServer < 0 {
				m.selectedServer = len(m.servers) - 1
			}
			m.showToolNames = false

			// Update scroll offset
			// Must match calculation in view.go
			listHeight := m.height - 15
			if listHeight < 3 {
				listHeight = 3
			}

			if m.selectedServer < m.serverListOffset {
				m.serverListOffset = m.selectedServer
			}
			// Handle wrap around case - if we wrapped to bottom, adjust offset to show bottom
			if m.selectedServer == len(m.servers)-1 {
				m.serverListOffset = len(m.servers) - listHeight
				if m.serverListOffset < 0 {
					m.serverListOffset = 0
				}
			}
			return m, nil

		case "down":
			m.selectedServer++
			if m.selectedServer >= len(m.servers) {
				m.selectedServer = 0
			}
			m.showToolNames = false

			// Update scroll offset
			// Must match calculation in view.go
			listHeight := m.height - 15
			if listHeight < 3 {
				listHeight = 3
			}

			if m.selectedServer >= m.serverListOffset+listHeight {
				m.serverListOffset = m.selectedServer - listHeight + 1
			}
			// Handle wrap around case - if we wrapped to top, reset offset
			if m.selectedServer == 0 {
				m.serverListOffset = 0
			}
			return m, nil

		case "s", "S":
			// Start/Stop server
			return m.handleServerStartStop()

		case "e", "E":
			// Enable/Disable server
			return m.handleServerEnableDisable()

		case "r", "R":
			// Restart server
			return m.handleServerRestart()

		case "a", "A":
			// Authenticate server (OAuth)
			return m.handleServerAuthenticate()

		case "l", "L":
			// Logout from server (OAuth)
			return m.handleServerLogout()

		case "t", "T":
			// Toggle tool names display
			m.showToolNames = !m.showToolNames
			return m, nil

		case "f", "F":
			// Refresh tools for HTTP servers
			return m.handleServerRefreshTools()
		}
	}

	// Handle help view
	if m.viewState == ViewHelp {
		if msg.String() == "enter" {
			m.viewState = ViewMain
			return m, nil
		}
	}

	return m, nil
}

// handleModelPickerInput handles input on the backend picker (step 0)
func (m *Model) handleModelPickerInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "down":
		if m.modelBackendChoice == 0 {
			m.modelBackendChoice = 1
		} else {
			m.modelBackendChoice = 0
		}
		return m, nil
	case "enter":
		m.errorMessage = ""
		if m.modelBackendChoice == 0 {
			// Ollama: focus URL input
			m.modelStep = 1
			m.ollamaInputs[0].Focus()
			return m, textinput.Blink
		}
		// Local keyword search: save and return to main view
		return m.handleLocalSearchSave()
	}
	return m, nil
}

// handleLocalSearchSave configures local keyword search (no LLM)
func (m *Model) handleLocalSearchSave() (tea.Model, tea.Cmd) {
	m.ensureSearchSettings()
	m.app.Config.Settings.Search.Backend = ""

	if err := m.SaveConfig(); err != nil {
		m.errorMessage = "Failed to save config: " + err.Error()
		return m, nil
	}

	m.viewState = ViewMain
	m.statusMessage = "Configured local keyword search"
	m.resetModelSetup()
	return m, nil
}

// handleOllamaURLInput handles input on the Ollama URL step (step 1)
func (m *Model) handleOllamaURLInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		// Advance to model name step
		m.modelStep = 2
		m.errorMessage = ""
		m.ollamaInputs[1].Focus()
		return m, textinput.Blink
	default:
		var cmd tea.Cmd
		m.ollamaInputs[0], cmd = m.ollamaInputs[0].Update(msg)
		return m, cmd
	}
}

// handleOllamaModelInput handles input on the Ollama model name step (step 2)
func (m *Model) handleOllamaModelInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		return m.handleOllamaSave()
	default:
		var cmd tea.Cmd
		m.ollamaInputs[1], cmd = m.ollamaInputs[1].Update(msg)
		return m, cmd
	}
}

// handleOllamaSave validates and saves Ollama configuration
func (m *Model) handleOllamaSave() (tea.Model, tea.Cmd) {
	modelName := m.ollamaInputs[1].Value()
	if modelName == "" {
		m.errorMessage = "Model name is required"
		return m, nil
	}

	ollamaURL := m.ollamaInputs[0].Value()
	if ollamaURL == "" {
		ollamaURL = "http://localhost:11434"
	}

	// Ensure settings exist
	m.ensureSearchSettings()

	m.app.Config.Settings.Search.Backend = "ollama"
	m.app.Config.Settings.Search.Ollama = &config.OllamaSettings{
		URL:   ollamaURL,
		Model: modelName,
	}

	if err := m.SaveConfig(); err != nil {
		m.errorMessage = "Failed to save config: " + err.Error()
		return m, nil
	}

	m.viewState = ViewMain
	m.statusMessage = fmt.Sprintf("Configured Ollama backend (%s)", modelName)
	m.resetModelSetup()
	return m, nil
}

// ensureSearchSettings initializes Config.Settings.Search if nil
func (m *Model) ensureSearchSettings() {
	if m.app.Config.Settings == nil {
		m.app.Config.Settings = &config.Settings{}
	}
	if m.app.Config.Settings.Search == nil {
		m.app.Config.Settings.Search = &config.SearchSettings{}
	}
}

// executeCommand executes the current command
func (m *Model) executeCommand() (tea.Model, tea.Cmd) {
	var cmdName string
	var args []string

	// If there's a selected suggestion, use it
	if len(m.suggestions) > 0 && m.selectedIdx < len(m.suggestions) {
		cmdName = m.suggestions[m.selectedIdx].Name
		// Parse any additional args from input
		input := m.commandInput.Value()
		if len(input) > len(cmdName) {
			_, args = parseCommand(input)
		}
	} else {
		cmdName, args = parseCommand(m.commandInput.Value())
	}

	if cmdName == "" {
		return m, nil
	}

	cmd, ok := m.commandRegistry.Get(cmdName)
	if !ok {
		m.errorMessage = "Unknown command: " + cmdName
		return m, nil
	}

	// Reset command input
	m.showCommandMenu = false
	m.commandInput.Reset()
	m.errorMessage = ""
	m.statusMessage = ""

	// Execute command
	ctx := m.createCommandContext(args)
	return m, cmd.Handler(ctx)
}

// handleCommandStarted handles when a command starts
func (m *Model) handleCommandStarted(msg commands.CommandStartedMsg) (tea.Model, tea.Cmd) {
	switch msg.Command {
	case "model":
		m.viewState = ViewModelConfig
		m.modelStep = 0
		if m.app.Config.Settings != nil && m.app.Config.Settings.Search != nil && m.app.Config.Settings.Search.Backend == "ollama" {
			m.modelBackendChoice = 0
		} else {
			m.modelBackendChoice = 1
		}
		return m, nil
	}
	return m, nil
}

// handleCommandCompleted handles command completion
func (m *Model) handleCommandCompleted(msg commands.CommandCompletedMsg) (tea.Model, tea.Cmd) {
	// Clear loading state
	m.loading = false
	m.loadingMessage = ""
	m.statusMessage = msg.Message
	m.errorMessage = ""

	// Handle specific command completions
	switch msg.Command {
	case "model":
		m.viewState = ViewMain
		m.resetModelSetup()
	case "authenticate":
		// Auto-restart server after successful auth
		if msg.Success && msg.Data != nil {
			if serverName, ok := msg.Data.(string); ok {
				return m.handleServerRestartByName(serverName)
			}
		}
	}

	return m, nil
}

// handleCommandError handles command errors
func (m *Model) handleCommandError(msg commands.CommandErrorMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.loadingMessage = ""
	m.errorMessage = msg.Error.Error()
	m.statusMessage = ""
	return m, nil
}

// handleCommandProgress handles command progress updates
func (m *Model) handleCommandProgress(msg commands.CommandProgressMsg) (tea.Model, tea.Cmd) {
	m.statusMessage = "Processing: " + msg.Step
	return m, nil
}

// handleServerStartStop toggles server start/stop
func (m *Model) handleServerStartStop() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	status, _ := m.GetServerStatus(serverName)

	if status == "running" {
		// Stop server
		if err := m.StopServer(serverName); err != nil {
			m.errorMessage = "Failed to stop: " + err.Error()
		} else {
			m.statusMessage = "Server '" + serverName + "' stopped"
		}
	} else {
		// Check if enabled
		serverCfg := m.app.Config.McpServers[serverName]
		if serverCfg == nil || !serverCfg.IsEnabled() {
			m.errorMessage = "Server must be enabled first (press E)"
			return m, nil
		}

		// Start server
		if err := m.StartServer(serverName); err != nil {
			m.errorMessage = "Failed to start: " + err.Error()
		} else {
			m.statusMessage = "Server '" + serverName + "' starting..."
		}
	}

	return m, nil
}

// handleServerEnableDisable toggles server enabled status
func (m *Model) handleServerEnableDisable() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	serverCfg := m.app.Config.McpServers[serverName]

	if serverCfg == nil {
		m.errorMessage = "Server config not found"
		return m, nil
	}

	// Toggle enabled status
	newEnabled := !serverCfg.IsEnabled()
	serverCfg.Enabled = config.BoolPtr(newEnabled)

	// If disabling a running server, stop it
	if !newEnabled {
		status, _ := m.GetServerStatus(serverName)
		if status == "running" {
			if err := m.StopServer(serverName); err != nil {
				m.errorMessage = "Failed to stop: " + err.Error()
				return m, nil
			}
		}
		m.statusMessage = "Server '" + serverName + "' disabled"
	} else {
		m.statusMessage = "Server '" + serverName + "' enabled (press S to start)"
	}

	// Save config
	if err := m.SaveConfig(); err != nil {
		m.errorMessage = "Failed to save config: " + err.Error()
	}

	return m, nil
}

// handleServerRestartByName restarts a server by name
func (m *Model) handleServerRestartByName(serverName string) (tea.Model, tea.Cmd) {
	status, _ := m.GetServerStatus(serverName)

	if status != "running" {
		// If not running, just start it
		if err := m.StartServer(serverName); err != nil {
			m.errorMessage = "Failed to start: " + err.Error()
		} else {
			m.statusMessage = "Server '" + serverName + "' starting..."
		}
		return m, nil
	}

	// If running, restart
	if err := m.RestartServer(serverName); err != nil {
		m.errorMessage = "Failed to restart: " + err.Error()
	} else {
		m.statusMessage = "Server '" + serverName + "' restarting..."
	}

	return m, nil
}

// handleServerRestart restarts a running server
func (m *Model) handleServerRestart() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	return m.handleServerRestartByName(serverName)
}

// handleServerRefreshTools refreshes tools for HTTP servers
func (m *Model) handleServerRefreshTools() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	serverCfg := m.app.Config.McpServers[serverName]

	// Only refresh for HTTP servers
	if serverCfg == nil || serverCfg.URL == "" {
		m.statusMessage = "Refresh only available for HTTP servers"
		return m, nil
	}

	status, _ := m.GetServerStatus(serverName)
	if status != "running" {
		m.errorMessage = "Server must be running to refresh tools"
		return m, nil
	}

	// Get server reference before async call
	server, err := m.app.Manager.GetServer(serverName)
	if err != nil {
		m.errorMessage = "Failed to get server: " + err.Error()
		return m, nil
	}

	// Show loading state and run async
	m.loading = true
	m.loadingMessage = "Refreshing tools for '" + serverName + "'..."
	return m, tea.Batch(
		m.spinner.Tick,
		func() tea.Msg {
			if err := server.RefreshTools(context.Background()); err != nil {
				return commands.CommandErrorMsg{
					Command: "refresh",
					Error:   err,
				}
			}
			return commands.CommandCompletedMsg{
				Command: "refresh",
				Success: true,
				Message: "Tools refreshed for '" + serverName + "'",
			}
		},
	)
}

// handleServerAuthenticate triggers OAuth authentication for a server
func (m *Model) handleServerAuthenticate() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	serverCfg := m.app.Config.McpServers[serverName]

	// Only for HTTP/SSE servers with URL
	if serverCfg == nil || serverCfg.URL == "" {
		m.errorMessage = "OAuth only available for HTTP/SSE servers"
		return m, nil
	}

	m.statusMessage = "Authenticating '" + serverName + "'... (check browser)"

	// Run OAuth in background
	return m, func() tea.Msg {
		if err := m.AuthenticateServerOAuth(serverName); err != nil {
			return commands.CommandErrorMsg{
				Command: "authenticate",
				Error:   err,
			}
		}
		return commands.CommandCompletedMsg{
			Command: "authenticate",
			Success: true,
			Message: "Authentication successful for '" + serverName + "'",
			Data:    serverName,
		}
	}
}

// handleServerLogout clears OAuth token for a server
func (m *Model) handleServerLogout() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	serverCfg := m.app.Config.McpServers[serverName]

	// Only for HTTP/SSE servers with URL
	if serverCfg == nil || serverCfg.URL == "" {
		m.errorMessage = "OAuth only available for HTTP/SSE servers"
		return m, nil
	}

	if err := m.LogoutServerOAuth(serverName); err != nil {
		m.errorMessage = "Failed to logout: " + err.Error()
	} else {
		m.statusMessage = "Logged out from '" + serverName + "'"
	}

	return m, nil
}
