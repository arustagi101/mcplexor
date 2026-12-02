package config

import (
	"maps"
	"slices"
)

// Config represents the complete application configuration
// Follows Claude Code's MCP configuration format
type Config struct {
	McpServers map[string]*ServerConfig `json:"mcpServers"`
	Settings   *Settings                `json:"settings,omitempty"`
}

// ServerConfig defines an MCP server configuration
// Compatible with Claude Code's format
type ServerConfig struct {
	// Description of what this server provides (required for find tool)
	Description string `json:"description,omitempty"` // e.g., "GitHub API for repos, issues, PRs"

	// Stdio transport fields
	Command string   `json:"command,omitempty"` // Command to execute (stdio)
	Args    []string `json:"args,omitempty"`    // Arguments to command (stdio)
	CWD     string   `json:"cwd,omitempty"`     // Working directory (stdio)

	// HTTP transport fields
	URL       string            `json:"url,omitempty"`       // HTTP endpoint URL
	Transport string            `json:"transport,omitempty"` // "http" when using URL
	Headers   map[string]string `json:"headers,omitempty"`   // HTTP headers (e.g., Authorization)

	// Common fields
	Env      map[string]string `json:"env,omitempty"`      // Environment variables
	Enabled  *bool             `json:"enabled,omitempty"`  // Enable/disable (nil = true)
	Disabled *bool             `json:"disabled,omitempty"` // Enable/disable alternative
	ClientID string            `json:"clientId,omitempty"` // OAuth Client ID
}

// ServerType represents the type of MCP server
type ServerType string

const (
	ServerTypeStdio ServerType = "stdio"
	ServerTypeHTTP  ServerType = "http" // HTTP streamable transport
	// ServerTypeSSE is deprecated, use ServerTypeHTTP instead
	ServerTypeSSE ServerType = "sse"
)

// GetType infers the server type from the configuration
func (s *ServerConfig) GetType() ServerType {
	if s.URL != "" || s.Transport == "http" {
		return ServerTypeHTTP
	}
	return ServerTypeStdio
}

// IsEnabled returns whether the server is enabled (default true)
func (s *ServerConfig) IsEnabled() bool {
	if s.Disabled != nil && *s.Disabled {
		return false
	}
	if s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

// Equals checks if two server configurations are identical (excluding visibility fields like Enabled/Disabled)
func (s *ServerConfig) Equals(other *ServerConfig) bool {
	if other == nil {
		return false
	}
	if s.Command != other.Command || s.URL != other.URL || s.Transport != other.Transport || s.CWD != other.CWD || s.ClientID != other.ClientID {
		return false
	}
	if len(s.Args) != len(other.Args) {
		return false
	}
	for i, arg := range s.Args {
		if arg != other.Args[i] {
			return false
		}
	}
	if len(s.Env) != len(other.Env) {
		return false
	}
	for k, v := range s.Env {
		if other.Env[k] != v {
			return false
		}
	}
	if len(s.Headers) != len(other.Headers) {
		return false
	}
	for k, v := range s.Headers {
		if other.Headers[k] != v {
			return false
		}
	}
	return true
}

// Settings represents global application settings
type Settings struct {
	LogLevel string          `json:"logLevel,omitempty"` // debug, info, warn, error
	Search   *SearchSettings `json:"search,omitempty"`
}

// SearchSettings configures the tool search backend
type SearchSettings struct {
	Backend string          `json:"backend,omitempty"` // "ollama" or "" (local keyword search)
	Ollama  *OllamaSettings `json:"ollama,omitempty"`
}

// OllamaSettings configures the local Ollama LLM backend
type OllamaSettings struct {
	URL   string `json:"url,omitempty"` // default: "http://localhost:11434"
	Model string `json:"model"`         // required, e.g. "qwen3:8b"
}

// Default returns a minimal default configuration
func Default() *Config {
	return &Config{
		McpServers: make(map[string]*ServerConfig),
	}
}

// GetOllamaURL returns the configured Ollama URL or the default
func (c *Config) GetOllamaURL() string {
	if c.Settings != nil && c.Settings.Search != nil && c.Settings.Search.Ollama != nil && c.Settings.Search.Ollama.URL != "" {
		return c.Settings.Search.Ollama.URL
	}
	return "http://localhost:11434"
}

// GetLogLevel returns the configured log level or empty string (disabled)
func (c *Config) GetLogLevel() string {
	if c.Settings != nil && c.Settings.LogLevel != "" {
		return c.Settings.LogLevel
	}
	return "" // Empty means logging disabled
}

// GetEnabledServers returns only enabled servers
func (c *Config) GetEnabledServers() map[string]*ServerConfig {
	enabled := make(map[string]*ServerConfig)
	for name, cfg := range c.McpServers {
		if cfg.IsEnabled() {
			enabled[name] = cfg
		}
	}
	return enabled
}

// Clone returns a deep copy of the configuration, so consumers on other goroutines
// (e.g. the server manager) never share maps or pointers with the mutable app config.
func (c *Config) Clone() *Config {
	out := Default()
	if c == nil {
		return out
	}
	for name, srv := range c.McpServers {
		out.McpServers[name] = srv.Clone()
	}
	if c.Settings != nil {
		settings := *c.Settings
		if settings.Search != nil {
			search := *settings.Search
			if search.Ollama != nil {
				ollama := *search.Ollama
				search.Ollama = &ollama
			}
			settings.Search = &search
		}
		out.Settings = &settings
	}
	return out
}

// Clone returns a deep copy of the server configuration.
func (s *ServerConfig) Clone() *ServerConfig {
	if s == nil {
		return nil
	}
	out := *s
	out.Args = slices.Clone(s.Args)
	out.Headers = maps.Clone(s.Headers)
	out.Env = maps.Clone(s.Env)
	if s.Enabled != nil {
		out.Enabled = BoolPtr(*s.Enabled)
	}
	if s.Disabled != nil {
		out.Disabled = BoolPtr(*s.Disabled)
	}
	return &out
}

// Helper to create a bool pointer
func BoolPtr(b bool) *bool {
	return &b
}
