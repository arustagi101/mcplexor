package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/arustagi101/mcplexor/internal/config"
)

const validDesc = "Official integration for managing resources, searching items, and automating team workflows cleanly"

func TestMCPAddFlagsAfterURLAndValidation(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cmd := NewMCPCommandWithPath(cfgPath)

	// Flags after positional URL (like --header) must be parsed, not silently dropped
	err := cmd.Run([]string{
		"add", "linear",
		"-d", validDesc,
		"-t", "http",
		"https://mcp.linear.app/mcp",
		"--header", "Authorization: Bearer tok123",
	})
	if err != nil {
		t.Fatalf("mcp add http failed: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	lin := cfg.McpServers["linear"]
	if lin == nil {
		t.Fatal("expected linear server to be saved")
	}
	if lin.URL != "https://mcp.linear.app/mcp" {
		t.Fatalf("unexpected URL: %q", lin.URL)
	}
	if got := lin.Headers["Authorization"]; got != "Bearer tok123" {
		t.Fatalf("expected Authorization header 'Bearer tok123', got %q", got)
	}

	// Reject unsupported transport
	err = cmd.Run([]string{"add", "badt", "-d", validDesc, "-t", "websocket", "ws://example.com"})
	if err == nil || !strings.Contains(err.Error(), "unsupported transport") {
		t.Fatalf("expected unsupported transport error, got %v", err)
	}

	// Reject malformed --header
	err = cmd.Run([]string{"add", "badh", "-d", validDesc, "-t", "http", "https://example.com", "--header", "NoColonHere"})
	if err == nil || !strings.Contains(err.Error(), "invalid header") {
		t.Fatalf("expected invalid header error, got %v", err)
	}

	// Reject malformed -e
	err = cmd.Run([]string{"add", "bade", "-d", validDesc, "-e", "NO_EQUALS", "--", "echo", "hi"})
	if err == nil || !strings.Contains(err.Error(), "invalid env var") {
		t.Fatalf("expected invalid env var error, got %v", err)
	}

	// Reject short description
	err = cmd.Run([]string{"add", "short", "-d", "too short", "--", "echo", "hi"})
	if err == nil || !strings.Contains(err.Error(), "too short") {
		t.Fatalf("expected short description error, got %v", err)
	}
}

func TestMCPEnableClearsDisabledField(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	initial := &config.Config{
		McpServers: map[string]*config.ServerConfig{
			"legacy": {
				Command:     "echo",
				Description: validDesc,
				Disabled:    config.BoolPtr(true),
			},
		},
	}
	if err := config.Save(cfgPath, initial); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	cmd := NewMCPCommandWithPath(cfgPath)
	if err := cmd.Run([]string{"enable", "legacy"}); err != nil {
		t.Fatalf("enable failed: %v", err)
	}

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !loaded.McpServers["legacy"].IsEnabled() {
		t.Fatal("expected legacy server to be enabled after 'mcp enable'")
	}

	if err := cmd.Run([]string{"disable", "legacy"}); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	loaded, err = config.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.McpServers["legacy"].IsEnabled() {
		t.Fatal("expected legacy server to be disabled after 'mcp disable'")
	}
}
