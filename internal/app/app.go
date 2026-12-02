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

	// Optional hooks: after config hot-reload, and after any server starts or stops
	onConfigReload      func(*config.Config)
	onServerStateChange func()

	// Ensure Shutdown is idempotent
	shutdownOnce sync.Once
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

	// Restrict the config dir to its owner. Chmod also tightens dirs created by older
	// versions, since MkdirAll only applies the mode when it creates the directory.
	if err := os.MkdirAll(configDir, 0700); err == nil {
		_ = os.Chmod(configDir, 0700)
	}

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
			app.notifyServerStateChange()
		},
		OnServerStopped: func(name string) {
			logger.Info("Server stopped", "name", name)
			app.notifyServerStateChange()
		},
		OnServerError: func(name string, err error) {
			logger.Error("Server error", "name", name, "error", err)
		},
	}
	app.Manager = server.NewManager(cfg, logger, callbacks)
	app.Manager.SetClientVersion(Version)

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

// SetOnConfigReload registers a callback invoked after configuration is hot-reloaded.
func (a *App) SetOnConfigReload(fn func(*config.Config)) {
	a.configMu.Lock()
	a.onConfigReload = fn
	a.configMu.Unlock()
}

// SetOnServerStateChange registers a callback invoked whenever a server starts or stops.
func (a *App) SetOnServerStateChange(fn func()) {
	a.configMu.Lock()
	a.onServerStateChange = fn
	a.configMu.Unlock()
}

func (a *App) notifyServerStateChange() {
	a.configMu.RLock()
	fn := a.onServerStateChange
	a.configMu.RUnlock()
	if fn != nil {
		fn()
	}
}

// WatchConfig starts a file watcher for the configuration file
func (a *App) WatchConfig() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("failed to create watcher: %w", err)
	}

	a.watcher = watcher
	a.watcherDone = make(chan struct{})

	cleanConfigPath := filepath.Clean(a.ConfigPath)
	configDir := filepath.Dir(cleanConfigPath)

	go func() {
		for {
			select {
			case <-a.watcherDone:
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				// Ignore unrelated files in the config directory (e.g. mcplexor.log)
				if filepath.Clean(event.Name) != cleanConfigPath {
					continue
				}
				if event.Has(fsnotify.Write) || event.Has(fsnotify.Create) {
					a.Logger.Info("Config file changed, reloading...")
					cfg, err := config.Load(a.ConfigPath)
					if err != nil {
						a.Logger.Error("Failed to reload config", "error", err)
						continue
					}
					// Safely update config with mutex
					a.configMu.Lock()
					a.Config = cfg
					reloadHook := a.onConfigReload
					a.configMu.Unlock()

					if err := a.Manager.LoadFromConfig(cfg); err != nil {
						a.Logger.Error("Failed to sync servers after config reload", "error", err)
					}
					if reloadHook != nil {
						reloadHook(cfg)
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

	// Watch the parent directory so atomic saves (temp file + rename) are reliably detected
	if err := watcher.Add(configDir); err != nil {
		// Fallback to watching the file directly if directory watch fails
		if err := watcher.Add(cleanConfigPath); err != nil {
			close(a.watcherDone)
			_ = watcher.Close()
			a.watcher = nil
			a.watcherDone = nil
			return fmt.Errorf("failed to watch config directory or file: %w", err)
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

// UpdateConfig mutates the current config safely under the write lock and persists it to disk.
func (a *App) UpdateConfig(fn func(cfg *config.Config)) error {
	a.configMu.Lock()
	if a.Config == nil {
		a.Config = config.Default()
	}
	fn(a.Config)
	err := config.Save(a.ConfigPath, a.Config)
	a.configMu.Unlock()
	return err
}

// SaveConfig persists the current config to disk under read lock protection.
func (a *App) SaveConfig() error {
	a.configMu.RLock()
	cfg := a.Config
	a.configMu.RUnlock()
	return config.Save(a.ConfigPath, cfg)
}

// StartServers starts all enabled servers
func (a *App) StartServers() error {
	return a.Manager.StartAll()
}

// Shutdown cleans up resources (idempotent)
func (a *App) Shutdown() {
	a.shutdownOnce.Do(func() {
		// Signal watcher goroutine to stop
		if a.watcherDone != nil {
			close(a.watcherDone)
		}
		if a.watcher != nil {
			_ = a.watcher.Close()
		}
		if a.Manager != nil {
			_ = a.Manager.Shutdown()
		}
		if a.LogFile != nil {
			_ = a.LogFile.Close()
		}
	})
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

	// Ensure dir exists with owner-only permissions
	if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
		return nil, nil, fmt.Errorf("failed to create log directory: %w", err)
	}

	// Open file with owner-only permissions
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open log file: %w", err)
	}
	// OpenFile only applies the mode on creation; tighten logs left world-readable by older versions.
	_ = file.Chmod(0600)

	// Use JSON handler for structured logging in file
	logger := slog.New(slog.NewJSONHandler(file, &slog.HandlerOptions{
		Level: logLevel,
	}))

	return logger, file, nil
}
