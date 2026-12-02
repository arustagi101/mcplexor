package search

import (
	"fmt"
	"log/slog"

	"github.com/arustagi101/mcplexor/internal/config"
)

// NewBackendFromConfig creates the appropriate search backend based on configuration.
// Returns nil (no error) when no AI search backend is configured, falling back to local keyword search.
func NewBackendFromConfig(cfg *config.Config, logger *slog.Logger) (Backend, error) {
	backendName := ""
	if cfg.Settings != nil && cfg.Settings.Search != nil {
		backendName = cfg.Settings.Search.Backend
	}

	switch backendName {
	case "ollama":
		return newOllamaFromConfig(cfg, logger)
	case "", "local":
		logger.Info("Using local keyword search")
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown search backend: %q", backendName)
	}
}

func newOllamaFromConfig(cfg *config.Config, logger *slog.Logger) (Backend, error) {
	if cfg.Settings == nil || cfg.Settings.Search == nil || cfg.Settings.Search.Ollama == nil {
		return nil, fmt.Errorf("ollama backend requires settings.search.ollama configuration")
	}

	ollCfg := cfg.Settings.Search.Ollama
	if ollCfg.Model == "" {
		return nil, fmt.Errorf("ollama backend requires settings.search.ollama.model")
	}

	baseURL := ollCfg.URL
	if baseURL == "" {
		baseURL = "http://localhost:11434"
	}

	logger.Info("Initializing Ollama search backend", "url", baseURL, "model", ollCfg.Model)
	return NewOllamaBackend(baseURL, ollCfg.Model, logger), nil
}
