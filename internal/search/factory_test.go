package search

import (
	"io"
	"log/slog"
	"testing"

	"github.com/arustagi101/mcplexor/internal/config"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewBackendFromConfig_LocalDefault(t *testing.T) {
	cfg := config.Default()
	backend, err := NewBackendFromConfig(cfg, testLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if backend != nil {
		t.Fatalf("expected nil backend for local default, got %T", backend)
	}
}

func TestNewBackendFromConfig_ExplicitLocal(t *testing.T) {
	cfg := &config.Config{
		Settings: &config.Settings{
			Search: &config.SearchSettings{Backend: "local"},
		},
	}
	backend, err := NewBackendFromConfig(cfg, testLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if backend != nil {
		t.Fatalf("expected nil backend for explicit local, got %T", backend)
	}
}

func TestNewBackendFromConfig_Ollama(t *testing.T) {
	cfg := &config.Config{
		Settings: &config.Settings{
			Search: &config.SearchSettings{
				Backend: "ollama",
				Ollama: &config.OllamaSettings{
					Model: "qwen3:8b",
				},
			},
		},
	}
	backend, err := NewBackendFromConfig(cfg, testLogger())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if backend == nil || backend.Name() != "ollama" {
		t.Fatalf("expected ollama backend, got %v", backend)
	}
}

func TestNewBackendFromConfig_OllamaMissingModel(t *testing.T) {
	cfg := &config.Config{
		Settings: &config.Settings{
			Search: &config.SearchSettings{
				Backend: "ollama",
				Ollama:  &config.OllamaSettings{},
			},
		},
	}
	if _, err := NewBackendFromConfig(cfg, testLogger()); err == nil {
		t.Fatal("expected error when ollama model is missing")
	}
}

func TestNewBackendFromConfig_UnknownBackend(t *testing.T) {
	cfg := &config.Config{
		Settings: &config.Settings{
			Search: &config.SearchSettings{Backend: "mcplexor"},
		},
	}
	if _, err := NewBackendFromConfig(cfg, testLogger()); err == nil {
		t.Fatal("expected error for removed mcplexor backend")
	}
}
