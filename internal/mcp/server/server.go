package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ErrServerShutDown is returned when an operation is attempted on a shut-down Server.
var ErrServerShutDown = errors.New("server is shut down")

// Server represents a managed MCP server connection using an actor pattern.
// Blocking I/O (connect, tool calls, tool refresh) runs outside the actor loop
// so status/info queries and concurrent tool calls never head-of-line block.
type Server struct {
	name          string
	config        *config.ServerConfig
	clientVersion string
	logger        *slog.Logger

	cmdCh   chan serverCommand
	eventCh chan<- Event

	doneCh       chan struct{}
	shutdownOnce sync.Once
}

type serverCommand interface {
	execute(s *serverState, logger *slog.Logger)
}

// serverState is owned exclusively by the actor goroutine.
type serverState struct {
	name          string
	config        *config.ServerConfig
	clientVersion string
	client        *mcp.Client
	session       *mcp.ClientSession
	ctx           context.Context
	cancel        context.CancelFunc
	status        Status
	startedAt     time.Time
	errorMsg      string
	tools         []*mcp.Tool
	eventCh       chan<- Event
}

// Actor commands

type prepareStartCommand struct {
	parentCtx context.Context
	resultCh  chan prepareStartResult
}

type prepareStartResult struct {
	cfg           *config.ServerConfig
	clientVersion string
	ctx           context.Context
	cancel        context.CancelFunc
	err           error
}

type finishStartCommand struct {
	ctx      context.Context
	cancel   context.CancelFunc
	client   *mcp.Client
	session  *mcp.ClientSession
	tools    []*mcp.Tool
	err      error
	resultCh chan error
}

type stopCommand struct {
	resultCh chan stopResult
}

type stopResult struct {
	session *mcp.ClientSession
	cancel  context.CancelFunc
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
	resultCh chan sessionSnapshot
}

type sessionSnapshot struct {
	status  Status
	session *mcp.ClientSession
}

type updateConfigCommand struct {
	cfg      *config.ServerConfig
	resultCh chan bool
}

type updateToolsCommand struct {
	tools    []*mcp.Tool
	resultCh chan struct{}
}

// NewServer creates a new server instance (actor pattern) reporting the given MCP client version.
func NewServer(name string, cfg *config.ServerConfig, clientVersion string, logger *slog.Logger, eventCh chan<- Event) *Server {
	if clientVersion == "" {
		clientVersion = "dev"
	}
	s := &Server{
		name:          name,
		config:        cfg,
		clientVersion: clientVersion,
		logger:        logger.With("server", name),
		cmdCh:         make(chan serverCommand, 16),
		eventCh:       eventCh,
		doneCh:        make(chan struct{}),
	}

	go s.run()

	return s
}

func (s *Server) run() {
	state := &serverState{
		name:          s.name,
		config:        s.config,
		clientVersion: s.clientVersion,
		status:        StatusStopped,
		tools:         make([]*mcp.Tool, 0),
		eventCh:       s.eventCh,
	}

	for {
		select {
		case cmd := <-s.cmdCh:
			cmd.execute(state, s.logger)
		case <-s.doneCh:
			if state.session != nil {
				_ = state.session.Close()
				state.session = nil
			}
			if state.cancel != nil {
				state.cancel()
				state.cancel = nil
			}
			return
		}
	}
}

func (s *Server) sendCmd(cmd serverCommand) bool {
	select {
	case <-s.doneCh:
		return false
	default:
	}
	select {
	case s.cmdCh <- cmd:
		return true
	case <-s.doneCh:
		return false
	}
}

// Name returns the server name (immutable, no channel needed).
func (s *Server) Name() string {
	return s.name
}

// Status returns the current server status.
func (s *Server) Status() Status {
	resultCh := make(chan Status, 1)
	if !s.sendCmd(&getStatusCommand{resultCh: resultCh}) {
		return StatusStopped
	}
	select {
	case st := <-resultCh:
		return st
	case <-s.doneCh:
		return StatusStopped
	}
}

// Info returns server information.
func (s *Server) Info() ServerInfo {
	resultCh := make(chan ServerInfo, 1)
	if !s.sendCmd(&getInfoCommand{resultCh: resultCh}) {
		return ServerInfo{Name: s.name, Status: StatusStopped}
	}
	select {
	case info := <-resultCh:
		return info
	case <-s.doneCh:
		return ServerInfo{Name: s.name, Status: StatusStopped}
	}
}

// Tools returns a copy of the list of tools.
func (s *Server) Tools() []*mcp.Tool {
	resultCh := make(chan []*mcp.Tool, 1)
	if !s.sendCmd(&getToolsCommand{resultCh: resultCh}) {
		return nil
	}
	select {
	case tools := <-resultCh:
		return tools
	case <-s.doneCh:
		return nil
	}
}

// Session returns the active MCP session.
func (s *Server) Session() *mcp.ClientSession {
	snap, ok := s.sessionSnapshot()
	if !ok {
		return nil
	}
	return snap.session
}

func (s *Server) sessionSnapshot() (sessionSnapshot, bool) {
	resultCh := make(chan sessionSnapshot, 1)
	if !s.sendCmd(&getSessionCommand{resultCh: resultCh}) {
		return sessionSnapshot{}, false
	}
	select {
	case snap := <-resultCh:
		return snap, true
	case <-s.doneCh:
		return sessionSnapshot{}, false
	}
}

// UpdateConfig updates the server configuration and returns true if a restart is needed.
func (s *Server) UpdateConfig(cfg *config.ServerConfig) bool {
	resultCh := make(chan bool, 1)
	if !s.sendCmd(&updateConfigCommand{cfg: cfg, resultCh: resultCh}) {
		return false
	}
	select {
	case restartNeeded := <-resultCh:
		return restartNeeded
	case <-s.doneCh:
		return false
	}
}

// Start connects to the upstream server and fetches its initial tool list.
// Network/process I/O runs outside the actor loop so Status/Info remain responsive.
func (s *Server) Start(parentCtx context.Context) error {
	prepCh := make(chan prepareStartResult, 1)
	if !s.sendCmd(&prepareStartCommand{parentCtx: parentCtx, resultCh: prepCh}) {
		return ErrServerShutDown
	}

	var prep prepareStartResult
	select {
	case prep = <-prepCh:
	case <-s.doneCh:
		return ErrServerShutDown
	}
	if prep.err != nil {
		return prep.err
	}

	// Create MCP client and connect outside the actor goroutine
	client := mcp.NewClient(
		&mcp.Implementation{
			Name:    "mcplexor",
			Version: prep.clientVersion,
		},
		nil,
	)

	var (
		session *mcp.ClientSession
		err     error
	)
	switch prep.cfg.GetType() {
	case config.ServerTypeStdio:
		session, err = connectStdio(prep.ctx, client, prep.cfg, s.logger)
	case config.ServerTypeHTTP, config.ServerTypeSSE:
		session, err = connectHTTP(prep.ctx, client, prep.cfg, s.logger)
	default:
		err = fmt.Errorf("unsupported server type: %s", prep.cfg.GetType())
	}

	var tools []*mcp.Tool
	if err == nil && session != nil {
		fetchCtx, cancel := context.WithTimeout(prep.ctx, 30*time.Second)
		listRes, listErr := session.ListTools(fetchCtx, nil)
		cancel()
		if listErr != nil {
			s.logger.Warn("Failed to fetch initial tools", "error", listErr)
		} else if listRes != nil {
			tools = listRes.Tools
		}
	}

	finishCh := make(chan error, 1)
	if !s.sendCmd(&finishStartCommand{
		ctx:      prep.ctx,
		cancel:   prep.cancel,
		client:   client,
		session:  session,
		tools:    tools,
		err:      err,
		resultCh: finishCh,
	}) {
		if session != nil {
			_ = session.Close()
		}
		prep.cancel()
		return ErrServerShutDown
	}

	select {
	case resErr := <-finishCh:
		return resErr
	case <-s.doneCh:
		return ErrServerShutDown
	}
}

// Stop stops the server connection and clears cached tool state.
func (s *Server) Stop() error {
	resultCh := make(chan stopResult, 1)
	if !s.sendCmd(&stopCommand{resultCh: resultCh}) {
		return nil
	}

	var res stopResult
	select {
	case res = <-resultCh:
	case <-s.doneCh:
		return nil
	}

	// Close session and cancel context outside the actor loop
	if res.session != nil {
		_ = res.session.Close()
	}
	if res.cancel != nil {
		res.cancel()
	}
	return nil
}

// RefreshTools re-fetches the tools list from the server outside the actor loop.
func (s *Server) RefreshTools(ctx context.Context) error {
	snap, ok := s.sessionSnapshot()
	if !ok {
		return ErrServerShutDown
	}
	if snap.status != StatusRunning || snap.session == nil {
		return fmt.Errorf("server not running")
	}

	s.logger.Debug("Refreshing tools list")

	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	result, err := snap.session.ListTools(fetchCtx, nil)
	if err != nil {
		s.logger.Warn("Failed to refresh tools", "error", err)
		return err
	}

	ackCh := make(chan struct{}, 1)
	if !s.sendCmd(&updateToolsCommand{tools: result.Tools, resultCh: ackCh}) {
		return ErrServerShutDown
	}
	select {
	case <-ackCh:
		return nil
	case <-s.doneCh:
		return ErrServerShutDown
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CallTool invokes a tool on this server without blocking the server actor loop.
func (s *Server) CallTool(ctx context.Context, name string, args map[string]interface{}) (*mcp.CallToolResult, error) {
	snap, ok := s.sessionSnapshot()
	if !ok {
		return nil, ErrServerShutDown
	}
	if snap.status != StatusRunning || snap.session == nil {
		return nil, fmt.Errorf("server not running")
	}

	s.logger.Debug("Calling tool", "name", name)

	return snap.session.CallTool(ctx, &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
}

// Shutdown signals the actor to stop (idempotent).
func (s *Server) Shutdown() {
	s.shutdownOnce.Do(func() {
		close(s.doneCh)
	})
}

// Command implementations (all fast, non-blocking state transitions)

func (c *getStatusCommand) execute(s *serverState, logger *slog.Logger) {
	c.resultCh <- s.status
}

func (c *getInfoCommand) execute(s *serverState, logger *slog.Logger) {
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
}

func (c *getToolsCommand) execute(s *serverState, logger *slog.Logger) {
	tools := make([]*mcp.Tool, len(s.tools))
	copy(tools, s.tools)
	c.resultCh <- tools
}

func (c *getSessionCommand) execute(s *serverState, logger *slog.Logger) {
	c.resultCh <- sessionSnapshot{
		status:  s.status,
		session: s.session,
	}
}

func (c *prepareStartCommand) execute(s *serverState, logger *slog.Logger) {
	if s.status == StatusRunning {
		c.resultCh <- prepareStartResult{err: fmt.Errorf("server already running")}
		return
	}
	if s.status == StatusStarting {
		c.resultCh <- prepareStartResult{err: fmt.Errorf("server is already starting")}
		return
	}
	if s.config == nil {
		c.resultCh <- prepareStartResult{err: fmt.Errorf("server configuration is missing")}
		return
	}

	logger.Info("Starting server connection")
	s.status = StatusStarting
	s.errorMsg = ""

	ctx, cancel := context.WithCancel(c.parentCtx)
	s.ctx = ctx
	s.cancel = cancel

	c.resultCh <- prepareStartResult{
		cfg:           s.config,
		clientVersion: s.clientVersion,
		ctx:           ctx,
		cancel:        cancel,
	}
}

func (c *finishStartCommand) execute(s *serverState, logger *slog.Logger) {
	// If the server was stopped while connecting, discard the new session cleanly
	if s.status != StatusStarting || s.ctx != c.ctx {
		if c.session != nil {
			_ = c.session.Close()
		}
		if c.cancel != nil {
			c.cancel()
		}
		c.resultCh <- fmt.Errorf("server start aborted")
		return
	}

	if c.err != nil {
		s.status = StatusError
		s.errorMsg = c.err.Error()
		s.tools = make([]*mcp.Tool, 0)
		s.startedAt = time.Time{}
		if s.cancel != nil {
			s.cancel()
			s.cancel = nil
		}
		s.ctx = nil
		logger.Error("Failed to start", "error", c.err)
		sendEvent(s.eventCh, Event{
			Type:      EventServerError,
			Server:    s.name,
			Timestamp: time.Now(),
			Data:      c.err,
		}, logger)
		c.resultCh <- c.err
		return
	}

	s.client = c.client
	s.session = c.session
	s.status = StatusRunning
	s.startedAt = time.Now()
	if c.tools != nil {
		s.tools = c.tools
	} else {
		s.tools = make([]*mcp.Tool, 0)
	}

	logger.Info("Server connected", "tools", len(s.tools))

	sendEvent(s.eventCh, Event{
		Type:      EventServerStarted,
		Server:    s.name,
		Timestamp: time.Now(),
	}, logger)

	if len(s.tools) > 0 {
		sendEvent(s.eventCh, Event{
			Type:      EventToolsChanged,
			Server:    s.name,
			Timestamp: time.Now(),
			Data:      s.tools,
		}, logger)
	}

	c.resultCh <- nil
}

func (c *stopCommand) execute(s *serverState, logger *slog.Logger) {
	if s.status != StatusRunning && s.status != StatusStarting {
		c.resultCh <- stopResult{}
		return
	}

	logger.Info("Stopping server")
	wasRunning := s.status == StatusRunning

	sess := s.session
	cancel := s.cancel

	s.session = nil
	s.cancel = nil
	s.ctx = nil
	s.tools = make([]*mcp.Tool, 0)
	s.startedAt = time.Time{}
	s.status = StatusStopped

	logger.Info("Server stopped")

	if wasRunning {
		sendEvent(s.eventCh, Event{
			Type:      EventServerStopped,
			Server:    s.name,
			Timestamp: time.Now(),
		}, logger)
	}

	c.resultCh <- stopResult{session: sess, cancel: cancel}
}

func (c *updateConfigCommand) execute(s *serverState, logger *slog.Logger) {
	restartNeeded := s.config == nil || !s.config.Equals(c.cfg)
	s.config = c.cfg
	c.resultCh <- restartNeeded
}

func (c *updateToolsCommand) execute(s *serverState, logger *slog.Logger) {
	if s.status != StatusRunning {
		if c.resultCh != nil {
			c.resultCh <- struct{}{}
		}
		return
	}

	s.tools = c.tools
	logger.Info("Registered tools", "count", len(c.tools))

	sendEvent(s.eventCh, Event{
		Type:      EventToolsChanged,
		Server:    s.name,
		Timestamp: time.Now(),
		Data:      c.tools,
	}, logger)

	if c.resultCh != nil {
		c.resultCh <- struct{}{}
	}
}

// Connection helpers

func connectStdio(ctx context.Context, client *mcp.Client, cfg *config.ServerConfig, logger *slog.Logger) (*mcp.ClientSession, error) {
	cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)

	if cfg.CWD != "" {
		cmd.Dir = cfg.CWD
	}

	cmd.Env = os.Environ()
	for k, v := range cfg.Env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
	}

	transport := &mcp.CommandTransport{
		Command: cmd,
	}

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to connect via stdio: %w", err)
	}

	return session, nil
}

func connectHTTP(ctx context.Context, client *mcp.Client, cfg *config.ServerConfig, logger *slog.Logger) (*mcp.ClientSession, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("URL is required for HTTP transport")
	}

	var baseTransport http.RoundTripper = http.DefaultTransport

	if len(cfg.Headers) > 0 {
		baseTransport = &headerRoundTripper{
			headers: cfg.Headers,
			base:    baseTransport,
		}
		logger.Debug("Added HTTP headers", "count", len(cfg.Headers))
	}

	hasAuthHeader := false
	for k := range cfg.Headers {
		if strings.ToLower(k) == "authorization" {
			hasAuthHeader = true
			break
		}
	}

	if !hasAuthHeader {
		logger.Debug("Enabling OAuth support for automatic authentication")
		oauthTransport, err := createOAuthTransport(baseTransport, logger)
		if err != nil {
			logger.Warn("Failed to create OAuth transport, falling back to standard", "error", err)
		} else {
			baseTransport = oauthTransport
		}
	}

	transport := &mcp.StreamableClientTransport{
		Endpoint: cfg.URL,
		HTTPClient: &http.Client{
			Transport: baseTransport,
			Timeout:   30 * time.Second,
		},
	}

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to connect via HTTP: %w", err)
	}

	return session, nil
}

// headerRoundTripper adds custom headers to HTTP requests without mutating the caller's request.
type headerRoundTripper struct {
	headers map[string]string
	base    http.RoundTripper
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	reqCopy := req.Clone(req.Context())
	for key, value := range h.headers {
		reqCopy.Header.Set(key, value)
	}
	return h.base.RoundTrip(reqCopy)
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
