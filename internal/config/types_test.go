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
