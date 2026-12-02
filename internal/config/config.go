package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Loader handles loading and saving configuration
type Loader interface {
	Load(path string) (*Config, error)
	Save(path string, cfg *Config) error
}

// FileLoader implements Loader for file-based config
type FileLoader struct{}

// NewFileLoader creates a new file-based config loader
func NewFileLoader() *FileLoader {
	return &FileLoader{}
}

// Load reads configuration from a JSON file
func (l *FileLoader) Load(path string) (*Config, error) {
	// Expand home directory
	path = ExpandPath(path)

	// Check if JSON file exists
	if _, err := os.Stat(path); os.IsNotExist(err) {
		// Return default config if no file exists
		return Default(), nil
	}

	// Read JSON file
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	// Parse JSON
	cfg := Default()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}

	// Ensure McpServers map is initialized
	if cfg.McpServers == nil {
		cfg.McpServers = make(map[string]*ServerConfig)
	}

	return cfg, nil
}

// Save writes configuration to a JSON file
func (l *FileLoader) Save(path string, cfg *Config) error {
	path = ExpandPath(path)

	// Ensure directory exists
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	// Marshal to JSON with indentation
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	// Write to file
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write config file: %w", err)
	}

	return nil
}

// ExpandPath expands ~ to home directory
func ExpandPath(path string) string {
	if len(path) > 0 && path[0] == '~' {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(home, path[1:])
	}
	return path
}

// Load is a convenience function to load config from a path
func Load(path string) (*Config, error) {
	loader := NewFileLoader()
	return loader.Load(path)
}

// Save is a convenience function to save config to a path
func Save(path string, cfg *Config) error {
	loader := NewFileLoader()
	return loader.Save(path, cfg)
}

// DefaultConfig returns a default configuration (alias for Default)
func DefaultConfig() *Config {
	return Default()
}

// SampleConfig returns the sample configuration with example servers
func SampleConfig() *Config {
	return &Config{
		McpServers: map[string]*ServerConfig{
			"filesystem": {
				Command:     "npx",
				Args:        []string{"-y", "@modelcontextprotocol/server-filesystem", "~"},
				Enabled:     BoolPtr(false),
				Description: "Provides secure, read-only and write access to the local filesystem, allowing tools to list directories, read file contents, and perform file operations within allowed paths.",
			},
			"linear": {
				URL:         "https://mcp.linear.app/mcp",
				Transport:   "http",
				Enabled:     BoolPtr(false),
				Description: "Official Linear integration for issue tracking, project management, and sprint planning. Allows creating issues, searching projects, and managing team workflows directly.",
			},
		},
	}
}

// EnsureConfigExists creates the config file with sample config if it doesn't exist
// Returns true if config was created, false if it already existed
func EnsureConfigExists(path string) (bool, error) {
	path = ExpandPath(path)

	// Check if config already exists
	if _, err := os.Stat(path); err == nil {
		return false, nil // Already exists
	}

	// Ensure directory exists
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, fmt.Errorf("failed to create config directory: %w", err)
	}

	// Write sample config
	cfg := SampleConfig()
	if err := Save(path, cfg); err != nil {
		return false, err
	}

	return true, nil
}
