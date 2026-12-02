package server

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MinDescriptionLength is the minimum required length for server descriptions
const MinDescriptionLength = 80

// validateServerDescription checks if a server has a valid description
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

// ManagerCallbacks defines callbacks for server events
type ManagerCallbacks struct {
	OnServerStarted func(name string)
	OnServerStopped func(name string)
	OnServerError   func(name string, err error)
	OnToolsChanged  func(name string, tools []*mcp.Tool)
}

// Manager manages multiple MCP server connections using actor pattern
type Manager struct {
	logger    *slog.Logger
	callbacks *ManagerCallbacks

	// Command channel for actor pattern
	cmdCh chan managerCommand

	// Event channel from servers
	eventCh chan Event

	// Context for lifecycle
	ctx    context.Context
	cancel context.CancelFunc

	// Done channel
	doneCh chan struct{}
}

// managerState is owned exclusively by the actor goroutine
type managerState struct {
	servers map[string]*Server
	config  *config.Config
}

// sortedServerNames returns server names in sorted order
func (s *managerState) sortedServerNames() []string {
	names := make([]string, 0, len(s.servers))
	for name := range s.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// managerCommand is the interface for all manager commands
type managerCommand interface {
	execute(s *managerState, m *Manager) error
}

// Command types

type loadConfigCommand struct {
	cfg      *config.Config
	resultCh chan error
}

type addServerCommand struct {
	name     string
	cfg      *config.ServerConfig
	resultCh chan error
}

type removeServerCommand struct {
	name     string
	resultCh chan error
}

type getServerCommand struct {
	name     string
	resultCh chan getServerResult
}

type getServerResult struct {
	server *Server
	err    error
}

type startServerCommand struct {
	name     string
	resultCh chan error
}

type stopServerCommand struct {
	name     string
	resultCh chan error
}

type restartServerCommand struct {
	name     string
	resultCh chan error
}

type startAllCommand struct {
	resultCh chan error
}

type stopAllCommand struct {
	resultCh chan error
}

type listServersCommand struct {
	resultCh chan []ServerInfo
}

type getServerNamesCommand struct {
	resultCh chan []string
}

type getServerStatusCommand struct {
	name     string
	resultCh chan Status
}

type getAllToolsCommand struct {
	resultCh chan []NamespacedTool
}

type callToolCommand2 struct {
	ctx            context.Context
	namespacedName string
	args           map[string]interface{}
	resultCh       chan callToolResult2
}

type callToolResult2 struct {
	result *mcp.CallToolResult
	err    error
}

type getCountsCommand struct {
	resultCh chan counts
}

type counts struct {
	running int
	total   int
}

type getServerURLCommand struct {
	name     string
	resultCh chan getServerURLResult
}

type getServerURLResult struct {
	url string
	err error
}

// NewManager creates a new server manager with actor pattern
func NewManager(cfg *config.Config, logger *slog.Logger, callbacks *ManagerCallbacks) *Manager {
	ctx, cancel := context.WithCancel(context.Background())

	m := &Manager{
		logger:    logger.With("component", "manager"),
		callbacks: callbacks,
		cmdCh:     make(chan managerCommand, 50),
		eventCh:   make(chan Event, 100),
		ctx:       ctx,
		cancel:    cancel,
		doneCh:    make(chan struct{}),
	}

	// Start the actor goroutine
	go m.run(cfg)

	// Start event processor
	go m.processEvents()

	return m
}

// run is the actor goroutine that owns all manager state
func (m *Manager) run(initialCfg *config.Config) {
	state := &managerState{
		servers: make(map[string]*Server),
		config:  initialCfg,
	}

	for {
		select {
		case cmd := <-m.cmdCh:
			if err := cmd.execute(state, m); err != nil {
				m.logger.Debug("Command error", "error", err)
			}
		case <-m.doneCh:
			// Cleanup: stop all servers
			for _, server := range state.servers {
				server.Stop()
				server.Shutdown()
			}
			return
		}
	}
}

// Public API methods - all communicate via channels

// LoadFromConfig loads servers from configuration
func (m *Manager) LoadFromConfig(cfg *config.Config) error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &loadConfigCommand{cfg: cfg, resultCh: resultCh}
	return <-resultCh
}

// AddServer adds a new server configuration
func (m *Manager) AddServer(name string, cfg *config.ServerConfig) error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &addServerCommand{name: name, cfg: cfg, resultCh: resultCh}
	return <-resultCh
}

// RemoveServer removes a server (stops it first if running)
func (m *Manager) RemoveServer(name string) error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &removeServerCommand{name: name, resultCh: resultCh}
	return <-resultCh
}

// Start starts a specific server
func (m *Manager) Start(name string) error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &startServerCommand{name: name, resultCh: resultCh}
	return <-resultCh
}

// Stop stops a specific server
func (m *Manager) Stop(name string) error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &stopServerCommand{name: name, resultCh: resultCh}
	return <-resultCh
}

// Restart restarts a specific server
func (m *Manager) Restart(name string) error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &restartServerCommand{name: name, resultCh: resultCh}
	return <-resultCh
}

// StartAll starts all enabled servers
func (m *Manager) StartAll() error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &startAllCommand{resultCh: resultCh}
	return <-resultCh
}

// StopAll stops all running servers
func (m *Manager) StopAll() error {
	resultCh := make(chan error, 1)
	m.cmdCh <- &stopAllCommand{resultCh: resultCh}
	return <-resultCh
}

// GetServer returns a server by name
func (m *Manager) GetServer(name string) (*Server, error) {
	resultCh := make(chan getServerResult, 1)
	m.cmdCh <- &getServerCommand{name: name, resultCh: resultCh}
	result := <-resultCh
	return result.server, result.err
}

// ListServers returns information about all servers
func (m *Manager) ListServers() []ServerInfo {
	resultCh := make(chan []ServerInfo, 1)
	m.cmdCh <- &listServersCommand{resultCh: resultCh}
	return <-resultCh
}

// GetServerNames returns the names of all servers
func (m *Manager) GetServerNames() []string {
	resultCh := make(chan []string, 1)
	m.cmdCh <- &getServerNamesCommand{resultCh: resultCh}
	return <-resultCh
}

// GetServerStatus returns the status of a server
func (m *Manager) GetServerStatus(name string) Status {
	resultCh := make(chan Status, 1)
	m.cmdCh <- &getServerStatusCommand{name: name, resultCh: resultCh}
	return <-resultCh
}

// GetAllTools returns all tools from all running servers
func (m *Manager) GetAllTools() []NamespacedTool {
	resultCh := make(chan []NamespacedTool, 1)
	m.cmdCh <- &getAllToolsCommand{resultCh: resultCh}
	return <-resultCh
}

// CallTool calls a namespaced tool (e.g., "github/search_repos")
func (m *Manager) CallTool(ctx context.Context, namespacedName string, args map[string]interface{}) (*mcp.CallToolResult, error) {
	resultCh := make(chan callToolResult2, 1)
	m.cmdCh <- &callToolCommand2{
		ctx:            ctx,
		namespacedName: namespacedName,
		args:           args,
		resultCh:       resultCh,
	}
	result := <-resultCh
	return result.result, result.err
}

// RunningCount returns the number of running servers
func (m *Manager) RunningCount() int {
	resultCh := make(chan counts, 1)
	m.cmdCh <- &getCountsCommand{resultCh: resultCh}
	return (<-resultCh).running
}

// TotalCount returns the total number of servers
func (m *Manager) TotalCount() int {
	resultCh := make(chan counts, 1)
	m.cmdCh <- &getCountsCommand{resultCh: resultCh}
	return (<-resultCh).total
}

// GetServerURL returns the URL of a server (for HTTP/SSE servers)
func (m *Manager) GetServerURL(name string) (string, error) {
	resultCh := make(chan getServerURLResult, 1)
	m.cmdCh <- &getServerURLCommand{name: name, resultCh: resultCh}
	result := <-resultCh
	return result.url, result.err
}

// Shutdown gracefully shuts down the manager
func (m *Manager) Shutdown() error {
	m.logger.Info("Shutting down manager")
	close(m.doneCh)
	m.cancel()
	return nil
}

// Command implementations

func (c *loadConfigCommand) execute(s *managerState, m *Manager) error {
	m.logger.Info("Syncing servers with new configuration")
	s.config = c.cfg

	// 1. Identify and remove servers no longer in config
	for name, srv := range s.servers {
		if _, exists := c.cfg.McpServers[name]; !exists {
			m.logger.Info("Removing server (no longer in config)", "name", name)
			srv.Stop()
			srv.Shutdown()
			delete(s.servers, name)
		}
	}

	// 2. Add new servers or update existing ones
	// Note: Servers are NOT auto-started here - use StartAll() to start them
	for name, serverCfg := range c.cfg.McpServers {
		if srv, exists := s.servers[name]; exists {
			// Update existing server config
			srv.UpdateConfig(serverCfg)
		} else {
			// Create new server (but don't start it)
			srv := NewServer(name, serverCfg, m.logger, m.eventCh)
			s.servers[name] = srv
			m.logger.Info("Loaded server", "name", name, "enabled", serverCfg.IsEnabled())
		}
	}

	c.resultCh <- nil
	return nil
}

func (c *addServerCommand) execute(s *managerState, m *Manager) error {
	if _, exists := s.servers[c.name]; exists {
		c.resultCh <- fmt.Errorf("server '%s' already exists", c.name)
		return nil
	}

	server := NewServer(c.name, c.cfg, m.logger, m.eventCh)
	s.servers[c.name] = server
	m.logger.Info("Added server", "name", c.name)

	c.resultCh <- nil
	return nil
}

func (c *removeServerCommand) execute(s *managerState, m *Manager) error {
	server, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- fmt.Errorf("server '%s' not found", c.name)
		return nil
	}

	// Remove from map first
	delete(s.servers, c.name)

	// Stop and shutdown server
	if err := server.Stop(); err != nil {
		m.logger.Warn("Error stopping server during removal", "name", c.name, "error", err)
	}
	server.Shutdown()

	m.logger.Info("Removed server", "name", c.name)
	c.resultCh <- nil
	return nil
}

func (c *getServerCommand) execute(s *managerState, m *Manager) error {
	server, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- getServerResult{nil, fmt.Errorf("server '%s' not found", c.name)}
		return nil
	}
	c.resultCh <- getServerResult{server, nil}
	return nil
}

func (c *startServerCommand) execute(s *managerState, m *Manager) error {
	server, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- fmt.Errorf("server '%s' not found", c.name)
		return nil
	}

	// Validate description before starting
	cfg := s.config.McpServers[c.name]
	if err := validateServerDescription(c.name, cfg); err != nil {
		c.resultCh <- err
		return nil
	}

	c.resultCh <- server.Start(m.ctx)
	return nil
}

func (c *stopServerCommand) execute(s *managerState, m *Manager) error {
	server, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- fmt.Errorf("server '%s' not found", c.name)
		return nil
	}
	c.resultCh <- server.Stop()
	return nil
}

func (c *restartServerCommand) execute(s *managerState, m *Manager) error {
	server, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- fmt.Errorf("server '%s' not found", c.name)
		return nil
	}

	// Validate description before restarting
	cfg := s.config.McpServers[c.name]
	if err := validateServerDescription(c.name, cfg); err != nil {
		c.resultCh <- err
		return nil
	}

	if err := server.Stop(); err != nil {
		c.resultCh <- fmt.Errorf("failed to stop server: %w", err)
		return nil
	}

	c.resultCh <- server.Start(m.ctx)
	return nil
}

func (c *startAllCommand) execute(s *managerState, m *Manager) error {
	m.logger.Info("Starting servers", "count", len(s.servers))

	var wg sync.WaitGroup
	errCh := make(chan error, len(s.servers))

	for name, server := range s.servers {
		// Check if enabled
		cfg := s.config.McpServers[name]
		if cfg != nil && !cfg.IsEnabled() {
			continue
		}

		// Validate description before starting
		if err := validateServerDescription(name, cfg); err != nil {
			errCh <- err
			continue
		}

		wg.Add(1)
		go func(srv *Server) {
			defer wg.Done()
			if err := srv.Start(m.ctx); err != nil {
				errCh <- fmt.Errorf("%s: %w", srv.Name(), err)
			}
		}(server)
	}

	wg.Wait()
	close(errCh)

	// Collect errors
	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		c.resultCh <- fmt.Errorf("failed to start %d servers", len(errs))
		return nil
	}

	c.resultCh <- nil
	return nil
}

func (c *stopAllCommand) execute(s *managerState, m *Manager) error {
	m.logger.Info("Stopping all servers")

	var wg sync.WaitGroup
	for _, server := range s.servers {
		if server.Status() == StatusRunning {
			wg.Add(1)
			go func(srv *Server) {
				defer wg.Done()
				srv.Stop()
			}(server)
		}
	}
	wg.Wait()

	c.resultCh <- nil
	return nil
}

func (c *listServersCommand) execute(s *managerState, m *Manager) error {
	names := s.sortedServerNames()
	list := make([]ServerInfo, 0, len(names))
	for _, name := range names {
		list = append(list, s.servers[name].Info())
	}
	c.resultCh <- list
	return nil
}

func (c *getServerNamesCommand) execute(s *managerState, m *Manager) error {
	c.resultCh <- s.sortedServerNames()
	return nil
}

func (c *getServerStatusCommand) execute(s *managerState, m *Manager) error {
	server, exists := s.servers[c.name]
	if !exists {
		c.resultCh <- StatusStopped
		return nil
	}
	c.resultCh <- server.Status()
	return nil
}

func (c *getAllToolsCommand) execute(s *managerState, m *Manager) error {
	serverNames := s.sortedServerNames()

	var tools []NamespacedTool
	for _, name := range serverNames {
		server := s.servers[name]
		if server.Status() != StatusRunning {
			continue
		}

		serverTools := server.Tools()
		// Sort tools within each server for consistency
		sort.Slice(serverTools, func(i, j int) bool {
			return serverTools[i].Name < serverTools[j].Name
		})

		for _, tool := range serverTools {
			tools = append(tools, NamespacedTool{
				ServerName:     name,
				Tool:           tool,
				NamespacedName: fmt.Sprintf("%s/%s", name, tool.Name),
			})
		}
	}
	c.resultCh <- tools
	return nil
}

func (c *callToolCommand2) execute(s *managerState, m *Manager) error {
	// Parse namespaced name
	serverName, toolName, err := parseNamespacedName(c.namespacedName)
	if err != nil {
		c.resultCh <- callToolResult2{nil, err}
		return nil
	}

	// Get server
	server, exists := s.servers[serverName]
	if !exists {
		c.resultCh <- callToolResult2{nil, fmt.Errorf("server '%s' not found", serverName)}
		return nil
	}

	// Call tool
	result, err := server.CallTool(c.ctx, toolName, c.args)
	c.resultCh <- callToolResult2{result, err}
	return nil
}

func (c *getCountsCommand) execute(s *managerState, m *Manager) error {
	running := 0
	for _, server := range s.servers {
		if server.Status() == StatusRunning {
			running++
		}
	}
	c.resultCh <- counts{running: running, total: len(s.servers)}
	return nil
}

func (c *getServerURLCommand) execute(s *managerState, m *Manager) error {
	// Get server config from state
	cfg, exists := s.config.McpServers[c.name]
	if !exists {
		c.resultCh <- getServerURLResult{"", fmt.Errorf("server '%s' not found", c.name)}
		return nil
	}

	// Return URL if it's an HTTP/SSE server
	if cfg.URL != "" {
		c.resultCh <- getServerURLResult{cfg.URL, nil}
		return nil
	}

	// For stdio servers, there's no URL
	c.resultCh <- getServerURLResult{"", fmt.Errorf("server '%s' is not an HTTP/SSE server", c.name)}
	return nil
}

// processEvents handles server events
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

// handleEvent processes a single event
func (m *Manager) handleEvent(event Event) {
	if m.callbacks == nil {
		return
	}

	switch event.Type {
	case EventServerStarted:
		if m.callbacks.OnServerStarted != nil {
			m.callbacks.OnServerStarted(event.Server)
		}
	case EventServerStopped:
		if m.callbacks.OnServerStopped != nil {
			m.callbacks.OnServerStopped(event.Server)
		}
	case EventServerError:
		if m.callbacks.OnServerError != nil {
			if err, ok := event.Data.(error); ok {
				m.callbacks.OnServerError(event.Server, err)
			}
		}
	case EventToolsChanged:
		if m.callbacks.OnToolsChanged != nil {
			if tools, ok := event.Data.([]*mcp.Tool); ok {
				m.callbacks.OnToolsChanged(event.Server, tools)
			}
		}
	}
}

// parseNamespacedName splits "server/tool" into parts
func parseNamespacedName(name string) (serverName, toolName string, err error) {
	for i, c := range name {
		if c == '/' {
			serverName = name[:i]
			toolName = name[i+1:]
			return
		}
	}
	return "", "", fmt.Errorf("invalid namespaced name: %s (expected 'server/tool')", name)
}
