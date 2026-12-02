package app

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/fsnotify/fsnotify"
)

// Version is set at build time via -ldflags; falls back to module build info for go install.
var Version = "dev"

func init() {
	if Version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		Version = strings.TrimPrefix(info.Main.Version, "v")
	}
}

// App encapsulates the application state and services
type App struct {
	Config     *config.Config
	ConfigPath string
	Logger     *slog.Logger
	LogFile    *os.File
	Manager    *server.Manager
	Version    string

	// Config watcher
	watcher     *fsnotify.Watcher
	watcherDone chan struct{}

	// Mutex to protect Config access during hot-reload
	configMu sync.RWMutex
}

// New creates and initializes a new App instance
func New() (*App, error) {
	// Paths
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}

	configDir := filepath.Join(homeDir, ".mcplexor")
	configPath := filepath.Join(configDir, "config.json")
	logPath := filepath.Join(configDir, "mcplexor.log")

	// Ensure config exists (creates sample config if not)
	if created, err := config.EnsureConfigExists(configPath); err != nil {
		// Non-fatal, continue with defaults
		_ = created
	}

	// Load configuration
	cfg, err := config.Load(configPath)
	if err != nil {
		// Use default if loading fails
		cfg = config.DefaultConfig()
	}

	// Setup logging (disabled by default - empty logLevel means no logging)
	var baseLogger *slog.Logger
	var logFile *os.File
	logLevel := cfg.GetLogLevel()
	if logLevel != "" {
		baseLogger, logFile, err = setupLogger(logPath, logLevel)
		if err != nil {
			// Fallback to no-op logger if file logging fails
			baseLogger = slog.New(slog.NewTextHandler(io.Discard, nil))
		}
	} else {
		// Logging disabled - use no-op logger
		baseLogger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	// Add version to every log entry
	logger := baseLogger.With("version", Version)

	app := &App{
		Config:     cfg,
		ConfigPath: configPath,
		Logger:     logger,
		LogFile:    logFile,
		Version:    Version,
	}

	// Initialize server manager
	callbacks := &server.ManagerCallbacks{
		OnServerStarted: func(name string) {
			logger.Info("Server started", "name", name)
		},
		OnServerStopped: func(name string) {
			logger.Info("Server stopped", "name", name)
		},
		OnServerError: func(name string, err error) {
			logger.Error("Server error", "name", name, "error", err)
		},
	}
	app.Manager = server.NewManager(cfg, logger, callbacks)

	// Load servers from config
	if err := app.Manager.LoadFromConfig(cfg); err != nil {
		logger.Warn("Failed to load servers from config", "error", err)
	}

	// Start watching config
	if err := app.WatchConfig(); err != nil {
		logger.Warn("Failed to start config watcher", "error", err)
	}

	return app, nil
}

// WatchConfig starts a file watcher for the configuration file
func (a *App) WatchConfig() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("failed to create watcher: %w", err)
	}

	a.watcher = watcher
	a.watcherDone = make(chan struct{})

	go func() {
		for {
			select {
			case <-a.watcherDone:
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if event.Has(fsnotify.Write) {
					a.Logger.Info("Config file changed, reloading...")
					cfg, err := config.Load(a.ConfigPath)
					if err != nil {
						a.Logger.Error("Failed to reload config", "error", err)
						continue
					}
					// Safely update config with mutex
					a.configMu.Lock()
					a.Config = cfg
					a.configMu.Unlock()

					if err := a.Manager.LoadFromConfig(cfg); err != nil {
						a.Logger.Error("Failed to sync servers after config reload", "error", err)
					}
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				a.Logger.Error("Config watcher error", "error", err)
			}
		}
	}()

	// Add the config file path to watch
	if err := watcher.Add(a.ConfigPath); err != nil {
		// If file doesn't exist, watch the directory instead
		configDir := filepath.Dir(a.ConfigPath)
		if err := watcher.Add(configDir); err != nil {
			return fmt.Errorf("failed to watch config path or directory: %w", err)
		}
	}

	return nil
}

// GetConfig returns the current config with read lock protection
func (a *App) GetConfig() *config.Config {
	a.configMu.RLock()
	defer a.configMu.RUnlock()
	return a.Config
}

// StartServers starts all enabled servers
func (a *App) StartServers() error {
	return a.Manager.StartAll()
}

// Shutdown cleans up resources
func (a *App) Shutdown() {
	// Signal watcher goroutine to stop
	if a.watcherDone != nil {
		close(a.watcherDone)
	}
	if a.watcher != nil {
		a.watcher.Close()
	}
	if a.Manager != nil {
		a.Manager.Shutdown()
	}
	if a.LogFile != nil {
		a.LogFile.Close()
	}
}

func setupLogger(logPath string, level string) (*slog.Logger, *os.File, error) {
	// Parse level
	var logLevel slog.Level
	switch strings.ToLower(level) {
	case "debug":
		logLevel = slog.LevelDebug
	case "warn":
		logLevel = slog.LevelWarn
	case "error":
		logLevel = slog.LevelError
	default:
		logLevel = slog.LevelInfo
	}

	// Ensure dir exists
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		return nil, nil, fmt.Errorf("failed to create log directory: %w", err)
	}

	// Open file
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open log file: %w", err)
	}

	// Use JSON handler for structured logging in file
	logger := slog.New(slog.NewJSONHandler(file, &slog.HandlerOptions{
		Level: logLevel,
	}))

	return logger, file, nil
}
