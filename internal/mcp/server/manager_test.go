package server

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/arustagi101/mcplexor/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestParseNamespacedName(t *testing.T) {
	srv, tool, err := parseNamespacedName("github/search_repos")
	if err != nil || srv != "github" || tool != "search_repos" {
		t.Fatalf("got (%q, %q, %v), want (github, search_repos, nil)", srv, tool, err)
	}

	// Tool name containing slash should preserve remainder
	srv, tool, err = parseNamespacedName("fs/path/read")
	if err != nil || srv != "fs" || tool != "path/read" {
		t.Fatalf("got (%q, %q, %v), want (fs, path/read, nil)", srv, tool, err)
	}

	for _, bad := range []string{"", "noslash", "/tool", "server/"} {
		if _, _, err := parseNamespacedName(bad); err == nil {
			t.Fatalf("expected error for invalid namespaced name %q", bad)
		}
	}
}

func TestManagerIsolatesConfigAndShutsDownSafely(t *testing.T) {
	srvCfg := &config.ServerConfig{
		URL:         "https://mcp.example.com/mcp",
		Transport:   "http",
		Description: strings.Repeat("a", MinDescriptionLength),
	}
	cfg := &config.Config{McpServers: map[string]*config.ServerConfig{"example": srvCfg}}

	mgr := NewManager(nil, discardLogger(), nil)
	if err := mgr.LoadFromConfig(cfg); err != nil {
		t.Fatalf("LoadFromConfig failed: %v", err)
	}

	// The caller (e.g. App.UpdateConfig) may keep mutating its config; the manager must not see it.
	srvCfg.URL = "https://changed.example.com/mcp"
	cfg.McpServers["other"] = &config.ServerConfig{}

	url, err := mgr.GetServerURL("example")
	if err != nil || url != "https://mcp.example.com/mcp" {
		t.Fatalf("GetServerURL = (%q, %v), want original URL", url, err)
	}
	if got := mgr.TotalCount(); got != 1 {
		t.Fatalf("TotalCount = %d, want 1", got)
	}

	if err := mgr.LoadFromConfig(config.Default()); err != nil {
		t.Fatalf("LoadFromConfig failed: %v", err)
	}
	if got := mgr.TotalCount(); got != 0 {
		t.Fatalf("TotalCount after removing all servers = %d, want 0", got)
	}
	// Shutdown must be idempotent and subsequent calls must return promptly instead of deadlocking
	_ = mgr.Shutdown()
	_ = mgr.Shutdown()

	done := make(chan struct{})
	go func() {
		if _, err := mgr.CallTool(context.Background(), "example/foo", nil); err == nil {
			t.Errorf("expected error calling tool after shutdown")
		}
		_ = mgr.ListServers()
		_ = mgr.RunningCount()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("manager calls deadlocked after Shutdown")
	}
}
