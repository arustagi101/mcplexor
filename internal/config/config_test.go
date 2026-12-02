package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveAndLoadPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mcplexor-cfg")
	cfgPath := filepath.Join(dir, "config.json")

	cfg := &Config{
		McpServers: map[string]*ServerConfig{
			"github": {
				Command:     "npx",
				Args:        []string{"-y", "@modelcontextprotocol/server-github"},
				Env:         map[string]string{"GITHUB_PAT": "secret-token"},
				Description: "GitHub API integration for managing repositories, issues, pull requests, and code search",
			},
		},
	}

	if err := Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat dir failed: %v", err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0700 {
			t.Fatalf("expected dir perm 0700, got %o", perm)
		}

		fileInfo, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("Stat config failed: %v", err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0600 {
			t.Fatalf("expected file perm 0600, got %o", perm)
		}
	}

	loaded, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.McpServers["github"] == nil {
		t.Fatal("expected github server in loaded config")
	}
	if got := loaded.McpServers["github"].Env["GITHUB_PAT"]; got != "secret-token" {
		t.Fatalf("expected env var 'secret-token', got %q", got)
	}
}

func TestServerConfigIsEnabled(t *testing.T) {
	cases := []struct {
		name string
		cfg  ServerConfig
		want bool
	}{
		{"default nil", ServerConfig{}, true},
		{"enabled true", ServerConfig{Enabled: BoolPtr(true)}, true},
		{"enabled false", ServerConfig{Enabled: BoolPtr(false)}, false},
		{"disabled true", ServerConfig{Disabled: BoolPtr(true)}, false},
		{"disabled true overrides enabled true", ServerConfig{Enabled: BoolPtr(true), Disabled: BoolPtr(true)}, false},
		{"disabled false", ServerConfig{Disabled: BoolPtr(false)}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.cfg.IsEnabled(); got != tc.want {
				t.Fatalf("IsEnabled() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestServerConfigEquals(t *testing.T) {
	a := &ServerConfig{
		Command: "npx",
		Args:    []string{"-y", "pkg"},
		Env:     map[string]string{"A": "1"},
		Headers: map[string]string{"X-Test": "val"},
	}
	b := &ServerConfig{
		Command: "npx",
		Args:    []string{"-y", "pkg"},
		Env:     map[string]string{"A": "1"},
		Headers: map[string]string{"X-Test": "val"},
		Enabled: BoolPtr(false), // visibility field ignored
	}
	if !a.Equals(b) {
		t.Fatal("expected configs to be equal")
	}
	b.Env["A"] = "2"
	if a.Equals(b) {
		t.Fatal("expected configs with different env to not be equal")
	}
	if a.Equals(nil) {
		t.Fatal("expected Equals(nil) to be false")
	}
}
