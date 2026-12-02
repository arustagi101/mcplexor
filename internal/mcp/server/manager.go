package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MinDescriptionLength is the minimum required length for server descriptions.
const MinDescriptionLength = 80

// ErrManagerShutDown is returned when an operation is attempted on a shut-down Manager.
var ErrManagerShutDown = errors.New("manager is shut down")

// validateServerDescription checks if a server has a valid description.
func validateServerDescription(name string, cfg *config.ServerConfig) error {
	if cfg == nil {
		return fmt.Errorf("server '%s': configuration not found", name)
	}
	if cfg.Description == "" {
		return fmt.Errorf("server '%s': description is required. Add a description with at least %d characters describing the server's capabilities", name, MinDescriptionLength)
	}
	if len(cfg.Description) < MinDescriptionLength {
		return fmt.Errorf("server '%s': description too short (%d chars). Minimum %d characters required to properly describe the server's capabilities", name, len(cfg.Description), MinDescriptionLength)
	}
	return nil
}

// ManagerCallbacks defines callbacks for server events.
type ManagerCallbacks struct {
	OnServerStarted func(name string)
	OnServerStopped func(name string)
	OnServerError   func(name string, err error)
	OnToolsChanged  func(name string, tools []*mcp.Tool)
}

// Manager manages multiple MCP server connections using an actor pattern.
// Blocking operations (Start, Stop, CallTool) execute outside the manager actor loop
// so concurrent requests never head-of-line block each other.
type Manager struct {
	logger        *slog.Logger
	callbacks     *ManagerCallbacks // immutable after construction
	clientVersion string
	versionMu     sync.RWMutex

	cmdCh   chan managerCommand
	eventCh chan Event

	ctx    context.Context
	cancel context.CancelFunc

	doneCh       chan struct{}
	shutdownOnce sync.Once
}

// managerState is owned exclusively by the actor goroutine.
type managerState struct {
	servers map[string]*Server
	config  *config.Config
}

func (s *managerState) sortedServerNames() []string {
	names := make([]string, 0, len(s.servers))
	for name := range s.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

type managerCommand interface {
	execute(s *managerState, m *Manager)
}

// Actor command types

type loadConfigCommand struct {
	cfg      *config.Config
	resultCh chan []*Server // removed servers to stop/shutdown outside actor
}

type getServerWithCfgCommand struct {
	name     string
	resultCh chan serverWithCfgResult
}

type serverWithCfgResult struct {
	server *Server
	cfg    *config.ServerConfig
	err    error
}

type snapshotServersCommand struct {
	resultCh chan []serverEntry
}

type serverEntry struct {
	name   string
	server *Server
	cfg    *config.ServerConfig
}

// NewManager creates a new server manager with actor pattern.
// The manager keeps its own deep copy of cfg, so callers may keep mutating theirs.
func NewManager(cfg *config.Config, logger *slog.Logger, callbacks *ManagerCallbacks) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	cfg = cfg.Clone()

	m := &Manager{
		logger:        logger.With("component", "manager"),
		callbacks:     callbacks,
		clientVersion: "dev",
		cmdCh:         make(chan managerCommand, 64),
		eventCh:       make(chan Event, 100),
		ctx:           ctx,
		cancel:        cancel,
		doneCh:        make(chan struct{}),
	}

	go m.run(cfg)
	go m.processEvents()

	return m
}

// SetClientVersion configures the MCP client version reported to upstream servers.
func (m *Manager) SetClientVersion(v string) {
	m.versionMu.Lock()
	if v != "" {
		m.clientVersion = v
	}
	m.versionMu.Unlock()
}

func (m *Manager) getClientVersion() string {
	m.versionMu.RLock()
	defer m.versionMu.RUnlock()
	return m.clientVersion
}

// run is the actor goroutine that owns all manager state.
func (m *Manager) run(initialCfg *config.Config) {
	state := &managerState{
		servers: make(map[string]*Server),
		config:  initialCfg,
	}

	for {
		select {
		case cmd := <-m.cmdCh:
			cmd.execute(state, m)
		case <-m.doneCh:
			for _, srv := range state.servers {
				_ = srv.Stop()
				srv.Shutdown()
			}
			return
		}
	}
}

func (m *Manager) sendCmd(cmd managerCommand) bool {
	select {
	case <-m.doneCh:
		return false
	default:
	}
	select {
	case m.cmdCh <- cmd:
		return true
	case <-m.doneCh:
		return false
	}
}

func (m *Manager) getServerEntry(name string) (*Server, *config.ServerConfig, error) {
	resultCh := make(chan serverWithCfgResult, 1)
	if !m.sendCmd(&getServerWithCfgCommand{name: name, resultCh: resultCh}) {
		return nil, nil, ErrManagerShutDown
	}
	select {
	case res := <-resultCh:
		return res.server, res.cfg, res.err
	case <-m.doneCh:
		return nil, nil, ErrManagerShutDown
	}
}

func (m *Manager) snapshotEntries() ([]serverEntry, bool) {
	resultCh := make(chan []serverEntry, 1)
	if !m.sendCmd(&snapshotServersCommand{resultCh: resultCh}) {
		return nil, false
	}
	select {
	case entries := <-resultCh:
		return entries, true
	case <-m.doneCh:
		return nil, false
	}
}

// Public API methods

// LoadFromConfig syncs servers with configuration. The manager keeps its own deep copy
// of cfg, so the caller's config can be mutated afterwards without racing the manager.
func (m *Manager) LoadFromConfig(cfg *config.Config) error {
	cfg = cfg.Clone()
	resultCh := make(chan []*Server, 1)
	if !m.sendCmd(&loadConfigCommand{cfg: cfg, resultCh: resultCh}) {
		return ErrManagerShutDown
	}

	var removed []*Server
	select {
	case removed = <-resultCh:
	case <-m.doneCh:
		return ErrManagerShutDown
	}

	for _, srv := range removed {
		_ = srv.Stop()
		srv.Shutdown()
	}
	return nil
}

// Start starts a specific server outside the manager actor loop.
func (m *Manager) Start(name string) error {
	srv, cfg, err := m.getServerEntry(name)
	if err != nil {
		return err
	}
	if err := validateServerDescription(name, cfg); err != nil {
		return err
	}
	return srv.Start(m.ctx)
}

// Stop stops a specific server outside the manager actor loop.
func (m *Manager) Stop(name string) error {
	srv, _, err := m.getServerEntry(name)
	if err != nil {
		return err
	}
	return srv.Stop()
}

// Restart restarts a specific server outside the manager actor loop.
func (m *Manager) Restart(name string) error {
	srv, cfg, err := m.getServerEntry(name)
	if err != nil {
		return err
	}
	if err := validateServerDescription(name, cfg); err != nil {
		return err
	}
	if err := srv.Stop(); err != nil {
		return fmt.Errorf("failed to stop server: %w", err)
	}
	return srv.Start(m.ctx)
}

// StartAll starts all enabled servers concurrently outside the manager actor loop.
func (m *Manager) StartAll() error {
	entries, ok := m.snapshotEntries()
	if !ok {
		return ErrManagerShutDown
	}

	m.logger.Info("Starting servers", "count", len(entries))

	var wg sync.WaitGroup
	errCh := make(chan error, len(entries))

	for _, entry := range entries {
		if entry.cfg != nil && !entry.cfg.IsEnabled() {
			continue
		}
		if err := validateServerDescription(entry.name, entry.cfg); err != nil {
			errCh <- err
			continue
		}

		wg.Add(1)
		go func(e serverEntry) {
			defer wg.Done()
			if err := e.server.Start(m.ctx); err != nil {
				errCh <- fmt.Errorf("%s: %w", e.name, err)
			}
		}(entry)
	}

	wg.Wait()
	close(errCh)

	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// StopAll stops all running servers concurrently outside the manager actor loop.
func (m *Manager) StopAll() error {
	entries, ok := m.snapshotEntries()
	if !ok {
		return ErrManagerShutDown
	}

	m.logger.Info("Stopping all servers")

	var wg sync.WaitGroup
	for _, entry := range entries {
		if entry.server.Status() == StatusRunning || entry.server.Status() == StatusStarting {
			wg.Add(1)
			go func(srv *Server) {
				defer wg.Done()
				_ = srv.Stop()
			}(entry.server)
		}
	}
	wg.Wait()
	return nil
}

// GetServer returns a server by name.
func (m *Manager) GetServer(name string) (*Server, error) {
	srv, _, err := m.getServerEntry(name)
	return srv, err
}

// ListServers returns information about all servers sorted by name.
func (m *Manager) ListServers() []ServerInfo {
	entries, ok := m.snapshotEntries()
	if !ok {
		return nil
	}
	list := make([]ServerInfo, 0, len(entries))
	for _, entry := range entries {
		list = append(list, entry.server.Info())
	}
	return list
}

// GetServerNames returns the sorted names of all servers.
func (m *Manager) GetServerNames() []string {
	entries, ok := m.snapshotEntries()
	if !ok {
		return nil
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.name
	}
	return names
}

// GetServerStatus returns the status of a server.
func (m *Manager) GetServerStatus(name string) Status {
	srv, _, err := m.getServerEntry(name)
	if err != nil {
		return StatusStopped
	}
	return srv.Status()
}

// GetAllTools returns all tools from all running servers.
func (m *Manager) GetAllTools() []NamespacedTool {
	entries, ok := m.snapshotEntries()
	if !ok {
		return nil
	}

	var tools []NamespacedTool
	for _, entry := range entries {
		if entry.server.Status() != StatusRunning {
			continue
		}

		serverTools := entry.server.Tools()
		sort.Slice(serverTools, func(i, j int) bool {
			return serverTools[i].Name < serverTools[j].Name
		})

		for _, tool := range serverTools {
			tools = append(tools, NamespacedTool{
				ServerName:     entry.name,
				Tool:           tool,
				NamespacedName: fmt.Sprintf("%s/%s", entry.name, tool.Name),
			})
		}
	}
	return tools
}

// CallTool calls a namespaced tool (e.g., "github/search_repos") without blocking the manager actor.
func (m *Manager) CallTool(ctx context.Context, namespacedName string, args map[string]interface{}) (*mcp.CallToolResult, error) {
	serverName, toolName, err := parseNamespacedName(namespacedName)
	if err != nil {
		return nil, err
	}

	srv, _, err := m.getServerEntry(serverName)
	if err != nil {
		return nil, err
	}

	return srv.CallTool(ctx, toolName, args)
}

// RunningCount returns the number of running servers.
func (m *Manager) RunningCount() int {
	entries, ok := m.snapshotEntries()
	if !ok {
		return 0
	}
	running := 0
	for _, entry := range entries {
		if entry.server.Status() == StatusRunning {
			running++
		}
	}
	return running
}

// TotalCount returns the total number of servers.
func (m *Manager) TotalCount() int {
	entries, ok := m.snapshotEntries()
	if !ok {
		return 0
	}
	return len(entries)
}

// GetServerURL returns the URL of a server (for HTTP/SSE servers).
func (m *Manager) GetServerURL(name string) (string, error) {
	_, cfg, err := m.getServerEntry(name)
	if err != nil {
		return "", err
	}
	if cfg == nil || cfg.URL == "" {
		return "", fmt.Errorf("server '%s' is not an HTTP/SSE server", name)
	}
	return cfg.URL, nil
}

// Shutdown gracefully shuts down the manager (idempotent).
func (m *Manager) Shutdown() error {
	m.shutdownOnce.Do(func() {
		m.logger.Info("Shutting down manager")
		close(m.doneCh)
		m.cancel()
	})
	return nil
}

// Command implementations (fast, state-only)

func (c *loadConfigCommand) execute(s *managerState, m *Manager) {
	m.logger.Info("Syncing servers with new configuration")
	s.config = c.cfg

	var removed []*Server
	for name, srv := range s.servers {
		if _, exists := c.cfg.McpServers[name]; !exists {
			m.logger.Info("Removing server (no longer in config)", "name", name)
			removed = append(removed, srv)
			delete(s.servers, name)
		}
	}

	ver := m.getClientVersion()
	for name, serverCfg := range c.cfg.McpServers {
		if srv, exists := s.servers[name]; exists {
			srv.UpdateConfig(serverCfg)
		} else {
			srv := NewServer(name, serverCfg, ver, m.logger, m.eventCh)
			s.servers[name] = srv
			m.logger.Info("Loaded server", "name", name, "enabled", serverCfg.IsEnabled())
		}
	}

	c.resultCh <- removed
}

func (c *getServerWithCfgCommand) execute(s *managerState, m *Manager) {
	srv, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- serverWithCfgResult{nil, nil, fmt.Errorf("server '%s' not found", c.name)}
		return
	}
	var cfg *config.ServerConfig
	if s.config != nil && s.config.McpServers != nil {
		cfg = s.config.McpServers[c.name]
	}
	c.resultCh <- serverWithCfgResult{srv, cfg, nil}
}

func (c *snapshotServersCommand) execute(s *managerState, m *Manager) {
	names := s.sortedServerNames()
	entries := make([]serverEntry, 0, len(names))
	for _, name := range names {
		var cfg *config.ServerConfig
		if s.config != nil && s.config.McpServers != nil {
			cfg = s.config.McpServers[name]
		}
		entries = append(entries, serverEntry{
			name:   name,
			server: s.servers[name],
			cfg:    cfg,
		})
	}
	c.resultCh <- entries
}

// Event processing

func (m *Manager) processEvents() {
	for {
		select {
		case event := <-m.eventCh:
			m.handleEvent(event)
		case <-m.ctx.Done():
			return
		}
	}
}

func (m *Manager) handleEvent(event Event) {
	cb := m.callbacks
	if cb == nil {
		return
	}

	switch event.Type {
	case EventServerStarted:
		if cb.OnServerStarted != nil {
			cb.OnServerStarted(event.Server)
		}
	case EventServerStopped:
		if cb.OnServerStopped != nil {
			cb.OnServerStopped(event.Server)
		}
	case EventServerError:
		if cb.OnServerError != nil {
			if err, ok := event.Data.(error); ok {
				cb.OnServerError(event.Server, err)
			}
		}
	case EventToolsChanged:
		if cb.OnToolsChanged != nil {
			if tools, ok := event.Data.([]*mcp.Tool); ok {
				cb.OnToolsChanged(event.Server, tools)
			}
		}
	}
}

// parseNamespacedName splits "server/tool" into parts.
func parseNamespacedName(name string) (serverName, toolName string, err error) {
	for i, c := range name {
		if c == '/' {
			serverName = name[:i]
			toolName = name[i+1:]
			if serverName == "" || toolName == "" {
				return "", "", fmt.Errorf("invalid namespaced name: %s (expected 'server/tool')", name)
			}
			return serverName, toolName, nil
		}
	}
	return "", "", fmt.Errorf("invalid namespaced name: %s (expected 'server/tool')", name)
}
