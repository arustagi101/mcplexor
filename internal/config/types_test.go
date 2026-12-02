package config

import "testing"

func TestGetOllamaURL(t *testing.T) {
	cfg := Default()
	if got := cfg.GetOllamaURL(); got != "http://localhost:11434" {
		t.Fatalf("expected default ollama URL, got %q", got)
	}

	cfg.Settings = &Settings{
		Search: &SearchSettings{
			Backend: "ollama",
			Ollama: &OllamaSettings{
				URL:   "http://127.0.0.1:11435",
				Model: "llama3",
			},
		},
	}
	if got := cfg.GetOllamaURL(); got != "http://127.0.0.1:11435" {
		t.Fatalf("expected custom ollama URL, got %q", got)
	}
}

func TestConfigCloneIsDeep(t *testing.T) {
	orig := &Config{
		McpServers: map[string]*ServerConfig{
			"github": {
				Command: "npx",
				Args:    []string{"-y"},
				Env:     map[string]string{"A": "1"},
				Headers: map[string]string{"X": "1"},
				Enabled: BoolPtr(true),
			},
		},
		Settings: &Settings{Search: &SearchSettings{Ollama: &OllamaSettings{Model: "m1"}}},
	}

	clone := orig.Clone()

	srv := orig.McpServers["github"]
	srv.Args[0] = "changed"
	srv.Env["A"] = "changed"
	srv.Headers["X"] = "changed"
	*srv.Enabled = false
	orig.Settings.Search.Ollama.Model = "changed"
	orig.McpServers["new"] = &ServerConfig{}

	got := clone.McpServers["github"]
	if got.Args[0] != "-y" || got.Env["A"] != "1" || got.Headers["X"] != "1" || !got.IsEnabled() {
		t.Fatalf("clone shares server state with original: %+v", got)
	}
	if clone.Settings.Search.Ollama.Model != "m1" {
		t.Fatal("clone shares settings with original")
	}
	if _, ok := clone.McpServers["new"]; ok {
		t.Fatal("clone shares McpServers map with original")
	}
}
