package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/arustagi101/mcplexor/internal/tui/styles"
)

const (
	maxSuggestionsShown  = 5
	commandBoxBaseHeight = 8
	listHeightOverhead   = 15
)

// View renders the UI
func (m *Model) View() string {
	if !m.ready {
		return "Initializing..."
	}

	if m.quitting {
		return styles.Muted.Render("Goodbye!")
	}

	switch m.viewState {
	case ViewModelConfig:
		return m.viewModelConfig()
	case ViewHelp:
		return m.viewHelp()
	case ViewServerList:
		return m.viewServerList()
	default:
		return m.viewMain()
	}
}

// viewMain renders the main view
func (m *Model) viewMain() string {
	var b strings.Builder

	// Header
	header := m.renderHeader()
	b.WriteString(header)
	b.WriteString("\n\n")

	// Status section
	statusSection := m.renderStatusSection()
	b.WriteString(statusSection)
	b.WriteString("\n\n")

	// Messages (success/error)
	if m.statusMessage != "" {
		b.WriteString(styles.Success.Render("✓ " + m.statusMessage))
		b.WriteString("\n\n")
	}
	if m.errorMessage != "" {
		b.WriteString(styles.Error.Render("✗ " + m.errorMessage))
		b.WriteString("\n\n")
	}

	// Loading indicator
	if m.loading {
		loadingText := m.loadingMessage
		if loadingText == "" {
			loadingText = "Processing..."
		}
		b.WriteString(m.spinner.View() + " " + styles.Muted.Render(loadingText))
		b.WriteString("\n\n")
	}

	// Spacer to push command box to bottom
	contentHeight := strings.Count(b.String(), "\n")
	commandBoxHeight := commandBoxBaseHeight
	if m.showCommandMenu {
		commandBoxHeight += min(len(m.suggestions), maxSuggestionsShown) + 2
	}
	spacerHeight := m.height - contentHeight - commandBoxHeight - 2
	if spacerHeight > 0 {
		b.WriteString(strings.Repeat("\n", spacerHeight))
	}

	// Command palette at bottom
	commandBox := m.renderCommandBox()
	b.WriteString(commandBox)

	return b.String()
}

// renderHeader renders the application header
func (m *Model) renderHeader() string {
	title := `
 __  __  ____ ____  _
|  \/  |/ ___|  _ \| | _____  _____  _ __
| |\/| | |   | |_) | |/ _ \ \/ / _ \| '__|
| |  | | |___|  __/| |  __/>  < (_) | |
|_|  |_|\____|_|   |_|\___/_/\_\___/|_|
`
	version := fmt.Sprintf("v%s", m.app.Version)
	// Right align roughly or just center it? Let's just put it muted below.
	return styles.Title.Render(title) + "\n" + styles.Muted.Render(version)
}

// renderStatusSection renders the status section
func (m *Model) renderStatusSection() string {
	var b strings.Builder

	// Model/backend status
	isOllama := m.app.Config.Settings != nil && m.app.Config.Settings.Search != nil && m.app.Config.Settings.Search.Backend == "ollama"
	var modelStatus string
	var modelStyle lipgloss.Style
	if isOllama {
		modelName := ""
		if m.app.Config.Settings.Search.Ollama != nil {
			modelName = m.app.Config.Settings.Search.Ollama.Model
		}
		modelStatus = fmt.Sprintf("Ollama (%s)", modelName)
		modelStyle = styles.StatusRunning
	} else {
		modelStatus = "Local Search (keyword)"
		modelStyle = styles.Value
	}

	modelLine := fmt.Sprintf("%s  %s",
		styles.Label.Render("Model:"),
		modelStyle.Render(modelStatus),
	)
	b.WriteString(modelLine)
	b.WriteString("\n")

	// Server count
	serverNames := m.GetServerNames()
	runningCount := 0
	for _, name := range serverNames {
		status, _ := m.GetServerStatus(name)
		if status == "running" {
			runningCount++
		}
	}

	serverLine := fmt.Sprintf("%s  %s",
		styles.Label.Render("Servers:"),
		styles.Value.Render(fmt.Sprintf("%d configured, %d running", len(serverNames), runningCount)),
	)
	b.WriteString(serverLine)
	b.WriteString("\n")

	// Config file path
	configPath := m.app.ConfigPath
	if configPath == "" {
		configPath = "~/.mcplexor/config.json"
	}
	configLine := fmt.Sprintf("%s  %s",
		styles.Label.Render("Config:"),
		styles.Muted.Render(configPath),
	)
	b.WriteString(configLine)

	if isOllama {
		b.WriteString("\n")
		ollamaLine := fmt.Sprintf("%s  %s",
			styles.Label.Render("Ollama:"),
			styles.Muted.Render(m.app.Config.GetOllamaURL()),
		)
		b.WriteString(ollamaLine)
	}

	return styles.SectionBox.Width(60).Render(b.String())
}

// renderCommandBox renders the command palette
func (m *Model) renderCommandBox() string {
	var b strings.Builder

	if m.showCommandMenu {
		// Show input with suggestions
		// Manually prepend slash to show what user typed
		b.WriteString(styles.CommandPrompt.Render("/"))

		input := m.commandInput.View()
		b.WriteString(input)
		b.WriteString("\n")

		// Suggestions dropdown
		if len(m.suggestions) > 0 {
			b.WriteString("\n")
			maxShow := min(len(m.suggestions), maxSuggestionsShown)

			// Calculate visible window to ensure selectedIdx is in view
			startIdx := 0
			if m.selectedIdx >= maxShow {
				startIdx = m.selectedIdx - maxShow + 1
			}
			endIdx := startIdx + maxShow

			for i := startIdx; i < endIdx; i++ {
				if i >= len(m.suggestions) {
					break
				}

				cmd := m.suggestions[i]
				if i == m.selectedIdx {
					line := fmt.Sprintf("  %s  %s",
						styles.CommandSuggestionSelected.Render(cmd.Name),
						styles.CommandDescription.Render(cmd.Description),
					)
					b.WriteString(line)
				} else {
					line := fmt.Sprintf("  %s  %s",
						styles.CommandSuggestion.Render(cmd.Name),
						styles.CommandDescription.Render(cmd.Description),
					)
					b.WriteString(line)
				}
				if i < endIdx-1 {
					b.WriteString("\n")
				}
			}
		}
	} else {
		// Show hint to open command palette
		hint := styles.Muted.Render("Press / to open command palette")
		b.WriteString(hint)
	}

	boxStyle := styles.CommandBox.Width(m.width - 4)
	return boxStyle.Render(b.String())
}

// viewModelConfig dispatches to the appropriate model setup view
func (m *Model) viewModelConfig() string {
	switch m.modelStep {
	case 0:
		return m.viewModelPicker()
	case 1:
		return m.viewOllamaURL()
	case 2:
		return m.viewOllamaModel()
	}
	return ""
}

// viewModelPicker renders the backend picker (step 0)
func (m *Model) viewModelPicker() string {
	var b strings.Builder

	title := styles.SectionTitle.Render("Configure Search Model")
	b.WriteString(title)
	b.WriteString("\n\n")

	options := []struct {
		name string
		desc string
	}{
		{"Ollama", "(local LLM)"},
		{"Local Search", "(keyword matching, no LLM)"},
	}

	for i, opt := range options {
		indicator := "  "
		if i == m.modelBackendChoice {
			indicator = styles.CommandSuggestionSelected.Render("▸ ")
		}
		name := opt.name
		if i == m.modelBackendChoice {
			name = styles.CommandSuggestionSelected.Render(opt.name)
		} else {
			name = styles.Value.Render(opt.name)
		}
		b.WriteString(indicator + name + " " + styles.Muted.Render(opt.desc))
		b.WriteString("\n")
	}

	b.WriteString("\n")
	b.WriteString(styles.Muted.Render("↑/↓ Navigate • Enter Select • Esc Cancel"))

	return styles.SectionBox.Width(70).Render(b.String())
}

// viewOllamaURL renders the Ollama URL input (step 1)
func (m *Model) viewOllamaURL() string {
	var b strings.Builder

	title := styles.SectionTitle.Render("Ollama Configuration")
	b.WriteString(title)
	b.WriteString("\n\n")

	b.WriteString(styles.InputLabel.Render("Ollama URL:"))
	b.WriteString("\n\n")
	b.WriteString(m.ollamaInputs[0].View())

	if m.errorMessage != "" {
		b.WriteString("\n\n")
		b.WriteString(styles.Error.Render("✗ " + m.errorMessage))
	}

	b.WriteString("\n\n")
	b.WriteString(styles.Muted.Render("Press Enter to continue, Esc to cancel"))

	return styles.SectionBox.Width(70).Render(b.String())
}

// viewOllamaModel renders the Ollama model name input (step 2)
func (m *Model) viewOllamaModel() string {
	var b strings.Builder

	title := styles.SectionTitle.Render("Ollama Configuration")
	b.WriteString(title)
	b.WriteString("\n\n")

	b.WriteString(styles.InputLabel.Render("Model name:"))
	b.WriteString("\n\n")
	b.WriteString(m.ollamaInputs[1].View())

	if m.errorMessage != "" {
		b.WriteString("\n\n")
		b.WriteString(styles.Error.Render("✗ " + m.errorMessage))
	}

	b.WriteString("\n\n")
	b.WriteString(styles.Muted.Render("Press Enter to save, Esc to cancel"))

	return styles.SectionBox.Width(70).Render(b.String())
}

// viewHelp renders the help view
func (m *Model) viewHelp() string {
	var b strings.Builder

	title := styles.SectionTitle.Render("Help")
	b.WriteString(title)
	b.WriteString("\n\n")

	// Available commands
	b.WriteString(styles.Bold.Render("Available Commands:"))
	b.WriteString("\n\n")

	commands := m.commandRegistry.List()
	for _, cmd := range commands {
		line := fmt.Sprintf("  %s\n    %s\n",
			styles.CommandSuggestionSelected.Render(cmd.Name),
			styles.Muted.Render(cmd.Description),
		)
		b.WriteString(line)
	}

	// Keyboard shortcuts
	b.WriteString("\n")
	b.WriteString(styles.Bold.Render("Keyboard Shortcuts:"))
	b.WriteString("\n\n")

	shortcuts := [][]string{
		{"/", "Open command palette"},
		{"Esc", "Close/Go back"},
		{"Tab", "Autocomplete command"},
		{"↑/↓", "Navigate suggestions"},
		{"Enter", "Execute/Confirm"},
		{"Ctrl+C", "Quit"},
	}

	for _, shortcut := range shortcuts {
		line := fmt.Sprintf("  %s  %s\n",
			styles.CommandSuggestionSelected.Render(padRight(shortcut[0], 10)),
			styles.Muted.Render(shortcut[1]),
		)
		b.WriteString(line)
	}

	b.WriteString("\n")
	b.WriteString(styles.Muted.Render("Press Enter or Esc to go back"))

	return styles.SectionBox.Width(70).Render(b.String())
}

// viewServerList renders the interactive server list view
func (m *Model) viewServerList() string {
	var b strings.Builder

	title := styles.SectionTitle.Render("MCP Servers")
	b.WriteString(title)
	b.WriteString("\n")

	// Build server info map once for tools/tokens data
	serverInfoMap := make(map[string]server.ServerInfo)
	for _, info := range m.app.Manager.ListServers() {
		serverInfoMap[info.Name] = info
	}

	if len(m.servers) == 0 {
		b.WriteString(styles.Muted.Render("No servers configured"))
		b.WriteString("\n\n")
		b.WriteString(styles.Muted.Render("Add servers with: mcplexor mcp add <name> ..."))
	} else {
		// Table header with tools/tokens columns
		header := fmt.Sprintf("  %s  %s  %s  %s  %s",
			styles.TableHeader.Render(padRight("NAME", 24)),
			styles.TableHeader.Render(padRight("STATUS", 12)),
			styles.TableHeader.Render(padRight("TYPE", 8)),
			styles.TableHeader.Render(padRight("TOOLS", 6)),
			styles.TableHeader.Render(padRight("TOKENS", 8)),
		)
		b.WriteString(header)
		b.WriteString("\n")
		b.WriteString(strings.Repeat("─", 70))
		b.WriteString("\n")

		// Calculate visible window
		listHeight := m.height - listHeightOverhead
		if listHeight < 3 {
			listHeight = 3
		}

		startIdx := m.serverListOffset
		endIdx := startIdx + listHeight
		if endIdx > len(m.servers) {
			endIdx = len(m.servers)
		}

		// Server rows
		for i := startIdx; i < endIdx; i++ {
			name := m.servers[i]
			serverCfg := m.app.Config.McpServers[name]
			serverType := "stdio"
			if serverCfg != nil {
				serverType = string(serverCfg.GetType())
			}

			// Get runtime info for tools/tokens
			info := serverInfoMap[name]
			toolCount := fmt.Sprintf("%d", info.ToolCount)
			tokenCount := fmt.Sprintf("%d", info.TokenCount)

			status, _ := m.GetServerStatus(name)
			statusText := "Stopped"
			statusStyle := styles.StatusStopped
			if status == "running" {
				statusText = "● Running"
				statusStyle = styles.StatusRunning
			} else if status == "starting" {
				statusText = "Starting..."
				statusStyle = styles.StatusStarting
			} else if status == "error" {
				statusText = "Error"
				statusStyle = styles.StatusError
			}

			var line string
			if i == m.selectedServer {
				line = fmt.Sprintf("▸ %s  %s  %s  %s  %s",
					styles.TableRowSelected.Render(padRight(name, 24)),
					statusStyle.Render(padRight(statusText, 12)),
					styles.TableRowSelected.Render(padRight(serverType, 8)),
					styles.Value.Render(padRight(toolCount, 6)),
					styles.Value.Render(padRight(tokenCount, 8)),
				)
			} else {
				line = fmt.Sprintf("  %s  %s  %s  %s  %s",
					styles.TableRow.Render(padRight(name, 24)),
					statusStyle.Render(padRight(statusText, 12)),
					styles.TableRow.Render(padRight(serverType, 8)),
					styles.Muted.Render(padRight(toolCount, 6)),
					styles.Muted.Render(padRight(tokenCount, 8)),
				)
			}
			b.WriteString(line)
			b.WriteString("\n")
		}

		// Fill remaining space if list is short
		renderedRows := endIdx - startIdx
		if renderedRows < listHeight {
			b.WriteString(strings.Repeat("\n", listHeight-renderedRows))
		}
	}

	b.WriteString("\n")

	// Show tool names if toggled
	if m.showToolNames && len(m.servers) > 0 && m.selectedServer < len(m.servers) {
		selectedName := m.servers[m.selectedServer]
		if info, ok := serverInfoMap[selectedName]; ok && len(info.Tools) > 0 {
			maxTools := 8
			toolNames := make([]string, 0, min(len(info.Tools), maxTools))
			for i, tool := range info.Tools {
				if i >= maxTools {
					break
				}
				toolNames = append(toolNames, tool.Name)
			}
			b.WriteString(styles.Label.Render("Tools: "))
			b.WriteString(styles.Muted.Render(strings.Join(toolNames, ", ")))
			if len(info.Tools) > maxTools {
				b.WriteString(styles.Muted.Render(fmt.Sprintf(" +%d more", len(info.Tools)-maxTools)))
			}
			b.WriteString("\n")
		} else {
			b.WriteString(styles.Muted.Render("No tools available"))
			b.WriteString("\n")
		}
	}

	b.WriteString("\n")

	// Show actions for selected server
	if len(m.servers) > 0 && m.selectedServer < len(m.servers) {
		selectedName := m.servers[m.selectedServer]
		status, _ := m.GetServerStatus(selectedName)
		serverCfg := m.app.Config.McpServers[selectedName]

		actions := []string{}
		if status == "running" {
			actions = append(actions, "s:Stop")
			actions = append(actions, "r:Restart")
			actions = append(actions, "t:Tools")
			// Refresh only for HTTP servers
			if serverCfg != nil && serverCfg.URL != "" {
				actions = append(actions, "f:Refresh")
			}
		} else {
			if serverCfg != nil && serverCfg.IsEnabled() {
				actions = append(actions, "s:Start")
			}
		}

		if serverCfg != nil {
			if serverCfg.IsEnabled() {
				actions = append(actions, "e:Disable")
			} else {
				actions = append(actions, "e:Enable")
			}
		}

		// OAuth actions for HTTP/SSE servers
		if serverCfg != nil && serverCfg.URL != "" {
			actions = append(actions, "a:Auth")
			actions = append(actions, "l:Logout")
		}

		b.WriteString(styles.Muted.Render(strings.Join(actions, " • ")))
	}

	b.WriteString("\n\n")
	b.WriteString(styles.Muted.Render("↑/↓: Navigate • Esc: Back"))

	return styles.SectionBox.Width(80).Render(b.String())
}

// Helper functions

func padRight(s string, length int) string {
	runes := []rune(s)
	if len(runes) >= length {
		return string(runes[:length])
	}
	return s + strings.Repeat(" ", length-len(runes))
}
