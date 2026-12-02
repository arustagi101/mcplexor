package server

import (
	"encoding/json"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// EstimateTokens estimates the token count for a tool based on its name, description, and input schema.
// Uses a simple heuristic: ~4 characters per token for English text.
func EstimateTokens(tool *mcp.Tool) int {
	if tool == nil {
		return 0
	}

	totalChars := len(tool.Name) + len(tool.Description)

	// Serialize input schema to JSON and count characters
	if tool.InputSchema != nil {
		if schemaBytes, err := json.Marshal(tool.InputSchema); err == nil {
			totalChars += len(schemaBytes)
		}
	}

	// Estimate: ~2.5 characters per token (realistic for JSON schemas with punctuation)
	tokens := float64(totalChars) / 2.5
	return int(tokens)
}

// Status represents the current state of a server
type Status string

const (
	StatusStopped  Status = "stopped"
	StatusStarting Status = "starting"
	StatusRunning  Status = "running"
	StatusStopping Status = "stopping"
	StatusError    Status = "error"
)

// ToolInfo contains tool information with token estimation
type ToolInfo struct {
	Name        string
	Description string
	TokenCount  int
}

// ServerInfo contains runtime information about a server
type ServerInfo struct {
	Name        string
	Description string // From config
	Status      Status
	StartedAt   time.Time
	Uptime      time.Duration
	Tools       []mcp.Tool
	Error       string
	ToolCount   int
	TokenCount  int // Total estimated tokens for all tools
}

// NamespacedTool represents a tool with its server namespace
type NamespacedTool struct {
	ServerName     string
	Tool           *mcp.Tool
	NamespacedName string // e.g., "github/search_repos"
}

// Event represents a server event for subscribers
type Event struct {
	Type      EventType
	Server    string
	Timestamp time.Time
	Data      interface{}
}

// EventType represents the type of server event
type EventType string

const (
	EventServerStarted EventType = "server_started"
	EventServerStopped EventType = "server_stopped"
	EventServerError   EventType = "server_error"
	EventToolsChanged  EventType = "tools_changed"
)
