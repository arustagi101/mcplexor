package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server represents a managed MCP server connection using actor pattern
type Server struct {
	name   string
	config *config.ServerConfig
	logger *slog.Logger

	// Command channel - all operations go through here
	cmdCh chan serverCommand

	// Event output channel
	eventCh chan<- Event

	// Done channel for shutdown
	doneCh chan struct{}
}

// serverCommand is the base interface for all server commands
type serverCommand interface {
	execute(s *serverState, logger *slog.Logger) error
}

// serverState is the internal state owned by the actor goroutine
type serverState struct {
	name      string
	config    *config.ServerConfig
	client    *mcp.Client
	session   *mcp.ClientSession
	ctx       context.Context
	cancel    context.CancelFunc
	status    Status
	startedAt time.Time
	errorMsg  string
	tools     []*mcp.Tool
	eventCh   chan<- Event
	cmdCh     chan serverCommand // for internal async updates
}

// Command types with embedded response channels

type startCommand struct {
	ctx      context.Context
	resultCh chan error
}

type stopCommand struct {
	resultCh chan error
}

type getStatusCommand struct {
	resultCh chan Status
}

type getInfoCommand struct {
	resultCh chan ServerInfo
}

type getToolsCommand struct {
	resultCh chan []*mcp.Tool
}

type getSessionCommand struct {
	resultCh chan *mcp.ClientSession
}

type callToolCommand struct {
	ctx      context.Context
	name     string
	args     map[string]interface{}
	resultCh chan callToolResult
}

type callToolResult struct {
	result *mcp.CallToolResult
	err    error
}

type updateConfigCommand struct {
	cfg      *config.ServerConfig
	resultCh chan bool // returns true if restart is needed
}

type refreshToolsCommand struct {
	ctx      context.Context
	resultCh chan error
}

// Internal command to update tools from async fetch
type updateToolsCommand struct {
	tools []*mcp.Tool
}

// NewServer creates a new server instance with actor pattern
func NewServer(name string, cfg *config.ServerConfig, logger *slog.Logger, eventCh chan<- Event) *Server {
	s := &Server{
		name:    name,
		config:  cfg,
		logger:  logger.With("server", name),
		cmdCh:   make(chan serverCommand, 10),
		eventCh: eventCh,
		doneCh:  make(chan struct{}),
	}

	// Start the actor goroutine
	go s.run()

	return s
}

// run is the actor goroutine that owns all server state
func (s *Server) run() {
	state := &serverState{
		name:    s.name,
		config:  s.config,
		status:  StatusStopped,
		tools:   make([]*mcp.Tool, 0),
		eventCh: s.eventCh,
		cmdCh:   s.cmdCh, // for internal async updates
	}

	for {
		select {
		case cmd := <-s.cmdCh:
			if err := cmd.execute(state, s.logger); err != nil {
				s.logger.Debug("Command error", "error", err)
			}
		case <-s.doneCh:
			// Cleanup before exiting
			if state.session != nil {
				state.session.Close()
			}
			if state.cancel != nil {
				state.cancel()
			}
			return
		}
	}
}

// Name returns the server name (immutable, no channel needed)
func (s *Server) Name() string {
	return s.name
}

// Status returns the current server status
func (s *Server) Status() Status {
	resultCh := make(chan Status, 1)
	s.cmdCh <- &getStatusCommand{resultCh: resultCh}
	return <-resultCh
}

// Info returns server information
func (s *Server) Info() ServerInfo {
	resultCh := make(chan ServerInfo, 1)
	s.cmdCh <- &getInfoCommand{resultCh: resultCh}
	return <-resultCh
}

// Start starts the server connection
func (s *Server) Start(parentCtx context.Context) error {
	resultCh := make(chan error, 1)
	s.cmdCh <- &startCommand{ctx: parentCtx, resultCh: resultCh}
	return <-resultCh
}

// Stop stops the server connection
func (s *Server) Stop() error {
	resultCh := make(chan error, 1)
	s.cmdCh <- &stopCommand{resultCh: resultCh}
	return <-resultCh
}

// Tools returns the list of tools
func (s *Server) Tools() []*mcp.Tool {
	resultCh := make(chan []*mcp.Tool, 1)
	s.cmdCh <- &getToolsCommand{resultCh: resultCh}
	return <-resultCh
}

// Session returns the active MCP session
func (s *Server) Session() *mcp.ClientSession {
	resultCh := make(chan *mcp.ClientSession, 1)
	s.cmdCh <- &getSessionCommand{resultCh: resultCh}
	return <-resultCh
}

// UpdateConfig updates the server configuration
func (s *Server) UpdateConfig(cfg *config.ServerConfig) bool {
	resultCh := make(chan bool, 1)
	s.cmdCh <- &updateConfigCommand{cfg: cfg, resultCh: resultCh}
	return <-resultCh
}

// RefreshTools re-fetches the tools list from the server (useful for HTTP servers)
func (s *Server) RefreshTools(ctx context.Context) error {
	resultCh := make(chan error, 1)
	s.cmdCh <- &refreshToolsCommand{ctx: ctx, resultCh: resultCh}
	return <-resultCh
}

// CallTool invokes a tool on this server
func (s *Server) CallTool(ctx context.Context, name string, args map[string]interface{}) (*mcp.CallToolResult, error) {
	resultCh := make(chan callToolResult, 1)
	s.cmdCh <- &callToolCommand{
		ctx:      ctx,
		name:     name,
		args:     args,
		resultCh: resultCh,
	}
	result := <-resultCh
	return result.result, result.err
}

// Shutdown signals the actor to stop
func (s *Server) Shutdown() {
	close(s.doneCh)
}

// Command implementations

func (c *getStatusCommand) execute(s *serverState, logger *slog.Logger) error {
	c.resultCh <- s.status
	return nil
}

func (c *getInfoCommand) execute(s *serverState, logger *slog.Logger) error {
	var uptime time.Duration
	if s.status == StatusRunning && !s.startedAt.IsZero() {
		uptime = time.Since(s.startedAt)
	}

	tools := make([]mcp.Tool, len(s.tools))
	totalTokens := 0
	for i, t := range s.tools {
		tools[i] = *t
		totalTokens += EstimateTokens(t)
	}

	// Get description from config if available
	description := ""
	if s.config != nil {
		description = s.config.Description
	}

	c.resultCh <- ServerInfo{
		Name:        s.name,
		Description: description,
		Status:      s.status,
		StartedAt:   s.startedAt,
		Uptime:      uptime,
		Tools:       tools,
		Error:       s.errorMsg,
		ToolCount:   len(s.tools),
		TokenCount:  totalTokens,
	}
	return nil
}

func (c *getToolsCommand) execute(s *serverState, logger *slog.Logger) error {
	// Return a copy to prevent external mutation
	tools := make([]*mcp.Tool, len(s.tools))
	copy(tools, s.tools)
	c.resultCh <- tools
	return nil
}

func (c *getSessionCommand) execute(s *serverState, logger *slog.Logger) error {
	c.resultCh <- s.session
	return nil
}

func (c *startCommand) execute(s *serverState, logger *slog.Logger) error {
	if s.status == StatusRunning {
		c.resultCh <- fmt.Errorf("server already running")
		return nil
	}

	logger.Info("Starting server connection")
	s.status = StatusStarting
	s.errorMsg = ""

	// Create context for this server
	s.ctx, s.cancel = context.WithCancel(c.ctx)

	// Create MCP client
	s.client = mcp.NewClient(
		&mcp.Implementation{
			Name:    "mcplexor",
			Version: "1.0.0",
		},
		nil,
	)

	// Connect based on server type
	var err error
	switch s.config.GetType() {
	case config.ServerTypeStdio:
		err = connectStdio(s, logger)
	case config.ServerTypeHTTP, config.ServerTypeSSE:
		err = connectHTTP(s, logger)
	default:
		err = fmt.Errorf("unsupported server type: %s", s.config.GetType())
	}

	if err != nil {
		s.status = StatusError
		s.errorMsg = err.Error()
		logger.Error("Failed to start", "error", err)
		c.resultCh <- err
		return nil
	}

	s.status = StatusRunning
	s.startedAt = time.Now()

	logger.Info("Server connected")

	// Send event
	sendEvent(s.eventCh, Event{
		Type:      EventServerStarted,
		Server:    s.name,
		Timestamp: time.Now(),
	}, logger)

	// Fetch tools asynchronously - capture what we need before spawning goroutine
	session := s.session
	ctx := s.ctx

	c.resultCh <- nil

	// Spawn goroutine to fetch tools and send back via command
	// We need to pass the command channel so it can send the update back
	go func(cmdCh chan<- serverCommand, session *mcp.ClientSession, ctx context.Context) {
		logger.Debug("Fetching tools list")

		if session == nil {
			logger.Warn("No active session")
			return
		}

		fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		result, err := session.ListTools(fetchCtx, nil)
		if err != nil {
			logger.Warn("Failed to fetch tools", "error", err)
			return
		}

		// Send update back to actor
		select {
		case cmdCh <- &updateToolsCommand{tools: result.Tools}:
		case <-ctx.Done():
			logger.Debug("Context cancelled while sending tools update")
		}
	}(s.cmdCh, session, ctx)

	return nil
}

func (c *stopCommand) execute(s *serverState, logger *slog.Logger) error {
	if s.status != StatusRunning {
		c.resultCh <- nil
		return nil
	}

	logger.Info("Stopping server")
	s.status = StatusStopping

	// Close session
	if s.session != nil {
		s.session.Close()
		s.session = nil
	}

	// Cancel context
	if s.cancel != nil {
		s.cancel()
	}

	s.status = StatusStopped

	logger.Info("Server stopped")

	// Send event
	sendEvent(s.eventCh, Event{
		Type:      EventServerStopped,
		Server:    s.name,
		Timestamp: time.Now(),
	}, logger)

	c.resultCh <- nil
	return nil
}

func (c *updateConfigCommand) execute(s *serverState, logger *slog.Logger) error {
	restartNeeded := !s.config.Equals(c.cfg)
	s.config = c.cfg
	c.resultCh <- restartNeeded
	return nil
}

func (c *updateToolsCommand) execute(s *serverState, logger *slog.Logger) error {
	s.tools = c.tools
	logger.Info("Registered tools", "count", len(c.tools))

	// Send event
	sendEvent(s.eventCh, Event{
		Type:      EventToolsChanged,
		Server:    s.name,
		Timestamp: time.Now(),
		Data:      c.tools,
	}, logger)

	return nil
}

func (c *refreshToolsCommand) execute(s *serverState, logger *slog.Logger) error {
	if s.status != StatusRunning || s.session == nil {
		c.resultCh <- fmt.Errorf("server not running")
		return nil
	}

	logger.Debug("Refreshing tools list")

	fetchCtx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()

	result, err := s.session.ListTools(fetchCtx, nil)
	if err != nil {
		logger.Warn("Failed to refresh tools", "error", err)
		c.resultCh <- err
		return nil
	}

	s.tools = result.Tools
	logger.Info("Refreshed tools", "count", len(result.Tools))

	// Send event
	sendEvent(s.eventCh, Event{
		Type:      EventToolsChanged,
		Server:    s.name,
		Timestamp: time.Now(),
		Data:      result.Tools,
	}, logger)

	c.resultCh <- nil
	return nil
}

func (c *callToolCommand) execute(s *serverState, logger *slog.Logger) error {
	if s.status != StatusRunning || s.session == nil {
		c.resultCh <- callToolResult{nil, fmt.Errorf("server not running")}
		return nil
	}

	logger.Debug("Calling tool", "name", c.name)

	// Pass arguments directly - the MCP SDK will handle JSON marshaling
	result, err := s.session.CallTool(c.ctx, &mcp.CallToolParams{
		Name:      c.name,
		Arguments: c.args,
	})

	c.resultCh <- callToolResult{result, err}
	return nil
}

// Helper functions

func connectStdio(s *serverState, logger *slog.Logger) error {
	// Build command
	cmd := exec.CommandContext(s.ctx, s.config.Command, s.config.Args...)

	// Set working directory if specified
	if s.config.CWD != "" {
		cmd.Dir = s.config.CWD
	}

	// Set environment
	cmd.Env = os.Environ()
	for k, v := range s.config.Env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
	}

	// Create CommandTransport (for connecting to stdio servers as a client)
	transport := &mcp.CommandTransport{
		Command: cmd,
	}

	// Connect
	session, err := s.client.Connect(s.ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("failed to connect via stdio: %w", err)
	}

	s.session = session
	return nil
}

func connectHTTP(s *serverState, logger *slog.Logger) error {
	if s.config.URL == "" {
		return fmt.Errorf("URL is required for HTTP transport")
	}

	// Create base HTTP client with optional OAuth support
	var baseTransport http.RoundTripper = http.DefaultTransport

	// Add custom headers if specified
	if len(s.config.Headers) > 0 {
		baseTransport = &headerRoundTripper{
			headers: s.config.Headers,
			base:    baseTransport,
		}
		logger.Debug("Added HTTP headers", "count", len(s.config.Headers))
	}

	// Wrap with OAuth transport if no authorization header is provided
	// This allows automatic OAuth flow when the server returns 401
	hasAuthHeader := false
	for k := range s.config.Headers {
		if strings.ToLower(k) == "authorization" {
			hasAuthHeader = true
			break
		}
	}

	if !hasAuthHeader {
		logger.Debug("Enabling OAuth support for automatic authentication")
		// Create OAuth-aware transport
		oauthTransport, err := createOAuthTransport(baseTransport, logger)
		if err != nil {
			logger.Warn("Failed to create OAuth transport, falling back to standard", "error", err)
		} else {
			baseTransport = oauthTransport
		}
	}

	// Create streamable HTTP transport
	transport := &mcp.StreamableClientTransport{
		Endpoint: s.config.URL,
		HTTPClient: &http.Client{
			Transport: baseTransport,
			Timeout:   30 * time.Second,
		},
	}

	// Connect
	session, err := s.client.Connect(s.ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("failed to connect via HTTP: %w", err)
	}

	s.session = session
	return nil
}

// headerRoundTripper adds custom headers to HTTP requests
type headerRoundTripper struct {
	headers map[string]string
	base    http.RoundTripper
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	for key, value := range h.headers {
		req.Header.Set(key, value)
	}
	return h.base.RoundTrip(req)
}

func sendEvent(eventCh chan<- Event, event Event, logger *slog.Logger) {
	if eventCh == nil {
		return
	}
	select {
	case eventCh <- event:
	default:
		logger.Warn("Event channel full, dropping event", "type", event.Type)
	}
}
