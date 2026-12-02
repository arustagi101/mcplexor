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

// Update handles messages and updates the model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		return m, nil

	case tea.KeyMsg:
		return m.handleKeyPress(msg)

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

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

	case serversStartedMsg:
		m.loading = false
		m.loadingMessage = ""
		if msg.err != nil {
			m.errorMessage = "Some servers failed to start"
		} else {
			runningCount := m.app.Manager.RunningCount()
			if runningCount > 0 {
				m.statusMessage = fmt.Sprintf("%d server(s) connected", runningCount)
			}
		}
		return m, nil
	}

	return m, nil
}

func (m *Model) handleKeyPress(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "ctrl+q":
		m.quitting = true
		return m, tea.Quit
	}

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
			if len(m.suggestions) > 0 {
				m.commandInput.SetValue(m.suggestions[m.selectedIdx].Name)
				m.commandInput.CursorEnd()
				m.updateSuggestions()
			}
			return m, nil

		case "enter":
			return m.executeCommand()

		default:
			var cmd tea.Cmd
			m.commandInput, cmd = m.commandInput.Update(msg)
			m.updateSuggestions()
			return m, cmd
		}
	}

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

	if m.viewState == ViewMain {
		switch msg.String() {
		case "/":
			m.showCommandMenu = true
			m.commandInput.Focus()
			m.updateSuggestions()
			return m, textinput.Blink
		}
	}

	if m.viewState == ViewServerList {
		// Refresh live server list so hot-reloaded config changes stay in sync
		m.servers = m.GetServerNames()
		if len(m.servers) == 0 {
			m.selectedServer = 0
			m.serverListOffset = 0
			return m, nil
		}
		if m.selectedServer >= len(m.servers) {
			m.selectedServer = len(m.servers) - 1
		}

		switch msg.String() {
		case "up":
			m.selectedServer--
			if m.selectedServer < 0 {
				m.selectedServer = len(m.servers) - 1
			}
			m.showToolNames = false

			listHeight := m.height - listHeightOverhead
			if listHeight < 3 {
				listHeight = 3
			}

			if m.selectedServer < m.serverListOffset {
				m.serverListOffset = m.selectedServer
			}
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

			listHeight := m.height - listHeightOverhead
			if listHeight < 3 {
				listHeight = 3
			}

			if m.selectedServer >= m.serverListOffset+listHeight {
				m.serverListOffset = m.selectedServer - listHeight + 1
			}
			if m.selectedServer == 0 {
				m.serverListOffset = 0
			}
			return m, nil

		case "s", "S":
			return m.handleServerStartStop()

		case "e", "E":
			return m.handleServerEnableDisable()

		case "r", "R":
			return m.handleServerRestart()

		case "a", "A":
			return m.handleServerAuthenticate()

		case "l", "L":
			return m.handleServerLogout()

		case "t", "T":
			m.showToolNames = !m.showToolNames
			return m, nil

		case "f", "F":
			return m.handleServerRefreshTools()
		}
	}

	if m.viewState == ViewHelp {
		if msg.String() == "enter" {
			m.viewState = ViewMain
			return m, nil
		}
	}

	return m, nil
}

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
			m.modelStep = 1
			m.ollamaInputs[0].Focus()
			return m, textinput.Blink
		}
		return m.handleLocalSearchSave()
	}
	return m, nil
}

func (m *Model) handleLocalSearchSave() (tea.Model, tea.Cmd) {
	err := m.app.UpdateConfig(func(cfg *config.Config) {
		ensureSearchSettings(cfg)
		cfg.Settings.Search.Backend = ""
	})
	if err != nil {
		m.errorMessage = "Failed to save config: " + err.Error()
		return m, nil
	}

	m.viewState = ViewMain
	m.statusMessage = "Configured local keyword search"
	m.resetModelSetup()
	return m, nil
}

func (m *Model) handleOllamaURLInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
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

	err := m.app.UpdateConfig(func(cfg *config.Config) {
		ensureSearchSettings(cfg)
		cfg.Settings.Search.Backend = "ollama"
		cfg.Settings.Search.Ollama = &config.OllamaSettings{
			URL:   ollamaURL,
			Model: modelName,
		}
	})
	if err != nil {
		m.errorMessage = "Failed to save config: " + err.Error()
		return m, nil
	}

	m.viewState = ViewMain
	m.statusMessage = fmt.Sprintf("Configured Ollama backend (%s)", modelName)
	m.resetModelSetup()
	return m, nil
}

func ensureSearchSettings(cfg *config.Config) {
	if cfg.Settings == nil {
		cfg.Settings = &config.Settings{}
	}
	if cfg.Settings.Search == nil {
		cfg.Settings.Search = &config.SearchSettings{}
	}
}

func (m *Model) executeCommand() (tea.Model, tea.Cmd) {
	var cmdName string
	var args []string

	if len(m.suggestions) > 0 && m.selectedIdx < len(m.suggestions) {
		cmdName = m.suggestions[m.selectedIdx].Name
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

	m.showCommandMenu = false
	m.commandInput.Reset()
	m.errorMessage = ""
	m.statusMessage = ""

	ctx := m.createCommandContext(args)
	return m, cmd.Handler(ctx)
}

func (m *Model) handleCommandStarted(msg commands.CommandStartedMsg) (tea.Model, tea.Cmd) {
	switch msg.Command {
	case "model":
		cfg := m.app.GetConfig()
		m.viewState = ViewModelConfig
		m.modelStep = 0
		if cfg.Settings != nil && cfg.Settings.Search != nil && cfg.Settings.Search.Backend == "ollama" {
			m.modelBackendChoice = 0
		} else {
			m.modelBackendChoice = 1
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) handleCommandCompleted(msg commands.CommandCompletedMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.loadingMessage = ""
	m.statusMessage = msg.Message
	m.errorMessage = ""

	switch msg.Command {
	case "model":
		m.viewState = ViewMain
		m.resetModelSetup()
	case "authenticate":
		if msg.Success && msg.Data != nil {
			if serverName, ok := msg.Data.(string); ok {
				return m.handleServerRestartByName(serverName)
			}
		}
	}

	return m, nil
}

func (m *Model) handleCommandError(msg commands.CommandErrorMsg) (tea.Model, tea.Cmd) {
	m.loading = false
	m.loadingMessage = ""
	m.errorMessage = msg.Error.Error()
	m.statusMessage = ""
	return m, nil
}

func (m *Model) handleCommandProgress(msg commands.CommandProgressMsg) (tea.Model, tea.Cmd) {
	m.statusMessage = "Processing: " + msg.Step
	return m, nil
}

// handleServerStartStop toggles server start/stop asynchronously so the UI never freezes.
func (m *Model) handleServerStartStop() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	status, _ := m.GetServerStatus(serverName)

	if status == "running" {
		m.loading = true
		m.loadingMessage = "Stopping '" + serverName + "'..."
		m.statusMessage = ""
		m.errorMessage = ""
		return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
			if err := m.StopServer(serverName); err != nil {
				return commands.CommandErrorMsg{Command: "stop", Error: fmt.Errorf("failed to stop '%s': %w", serverName, err)}
			}
			return commands.CommandCompletedMsg{Command: "stop", Success: true, Message: "Server '" + serverName + "' stopped"}
		})
	}

	cfg := m.app.GetConfig()
	serverCfg := cfg.McpServers[serverName]
	if serverCfg == nil || !serverCfg.IsEnabled() {
		m.errorMessage = "Server must be enabled first (press E)"
		return m, nil
	}

	m.loading = true
	m.loadingMessage = "Starting '" + serverName + "'..."
	m.statusMessage = ""
	m.errorMessage = ""
	return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
		if err := m.StartServer(serverName); err != nil {
			return commands.CommandErrorMsg{Command: "start", Error: fmt.Errorf("failed to start '%s': %w", serverName, err)}
		}
		return commands.CommandCompletedMsg{Command: "start", Success: true, Message: "Server '" + serverName + "' started"}
	})
}

// handleServerEnableDisable toggles server enabled status safely under the config mutex.
func (m *Model) handleServerEnableDisable() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	var (
		found      bool
		newEnabled bool
	)

	err := m.app.UpdateConfig(func(cfg *config.Config) {
		serverCfg := cfg.McpServers[serverName]
		if serverCfg == nil {
			return
		}
		found = true
		newEnabled = !serverCfg.IsEnabled()
		serverCfg.Enabled = config.BoolPtr(newEnabled)
		serverCfg.Disabled = nil // Clear deprecated Disabled field so enabling always takes effect
	})

	if !found {
		m.errorMessage = "Server config not found"
		return m, nil
	}
	if err != nil {
		m.errorMessage = "Failed to save config: " + err.Error()
		return m, nil
	}

	if !newEnabled {
		status, _ := m.GetServerStatus(serverName)
		if status == "running" {
			m.loading = true
			m.loadingMessage = "Stopping '" + serverName + "'..."
			return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
				if err := m.StopServer(serverName); err != nil {
					return commands.CommandErrorMsg{Command: "disable", Error: fmt.Errorf("disabled '%s', but failed to stop: %w", serverName, err)}
				}
				return commands.CommandCompletedMsg{Command: "disable", Success: true, Message: "Server '" + serverName + "' disabled"}
			})
		}
		m.statusMessage = "Server '" + serverName + "' disabled"
	} else {
		m.statusMessage = "Server '" + serverName + "' enabled (press S to start)"
	}

	return m, nil
}

// handleServerRestartByName restarts (or starts) a server asynchronously.
func (m *Model) handleServerRestartByName(serverName string) (tea.Model, tea.Cmd) {
	status, _ := m.GetServerStatus(serverName)

	m.loading = true
	m.statusMessage = ""
	m.errorMessage = ""

	if status != "running" {
		m.loadingMessage = "Starting '" + serverName + "'..."
		return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
			if err := m.StartServer(serverName); err != nil {
				return commands.CommandErrorMsg{Command: "start", Error: fmt.Errorf("failed to start '%s': %w", serverName, err)}
			}
			return commands.CommandCompletedMsg{Command: "start", Success: true, Message: "Server '" + serverName + "' started"}
		})
	}

	m.loadingMessage = "Restarting '" + serverName + "'..."
	return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
		if err := m.RestartServer(serverName); err != nil {
			return commands.CommandErrorMsg{Command: "restart", Error: fmt.Errorf("failed to restart '%s': %w", serverName, err)}
		}
		return commands.CommandCompletedMsg{Command: "restart", Success: true, Message: "Server '" + serverName + "' restarted"}
	})
}

func (m *Model) handleServerRestart() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	return m.handleServerRestartByName(serverName)
}

func (m *Model) handleServerRefreshTools() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	cfg := m.app.GetConfig()
	serverCfg := cfg.McpServers[serverName]

	if serverCfg == nil || serverCfg.URL == "" {
		m.statusMessage = "Refresh only available for HTTP servers"
		return m, nil
	}

	status, _ := m.GetServerStatus(serverName)
	if status != "running" {
		m.errorMessage = "Server must be running to refresh tools"
		return m, nil
	}

	srv, err := m.app.Manager.GetServer(serverName)
	if err != nil {
		m.errorMessage = "Failed to get server: " + err.Error()
		return m, nil
	}

	m.loading = true
	m.loadingMessage = "Refreshing tools for '" + serverName + "'..."
	return m, tea.Batch(
		m.spinner.Tick,
		func() tea.Msg {
			if err := srv.RefreshTools(context.Background()); err != nil {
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

func (m *Model) handleServerAuthenticate() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	cfg := m.app.GetConfig()
	serverCfg := cfg.McpServers[serverName]

	if serverCfg == nil || serverCfg.URL == "" {
		m.errorMessage = "OAuth only available for HTTP/SSE servers"
		return m, nil
	}

	m.loading = true
	m.loadingMessage = "Authenticating '" + serverName + "'... (check browser)"
	m.statusMessage = ""
	m.errorMessage = ""

	return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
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
	})
}

func (m *Model) handleServerLogout() (tea.Model, tea.Cmd) {
	if m.selectedServer >= len(m.servers) {
		return m, nil
	}

	serverName := m.servers[m.selectedServer]
	cfg := m.app.GetConfig()
	serverCfg := cfg.McpServers[serverName]

	if serverCfg == nil || serverCfg.URL == "" {
		m.errorMessage = "OAuth only available for HTTP/SSE servers"
		return m, nil
	}

	m.loading = true
	m.loadingMessage = "Logging out from '" + serverName + "'..."
	m.statusMessage = ""
	m.errorMessage = ""

	return m, tea.Batch(m.spinner.Tick, func() tea.Msg {
		if err := m.LogoutServerOAuth(serverName); err != nil {
			return commands.CommandErrorMsg{
				Command: "logout",
				Error:   fmt.Errorf("failed to logout: %w", err),
			}
		}
		return commands.CommandCompletedMsg{
			Command: "logout",
			Success: true,
			Message: "Logged out from '" + serverName + "'",
		}
	})
}
