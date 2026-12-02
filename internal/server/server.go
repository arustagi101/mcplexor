package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/arustagi101/mcplexor/internal/config"
	mcpserver "github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/arustagi101/mcplexor/internal/search"
)

// MCPlexorServer is the HTTP MCP server that multiplexes multiple MCP servers
type MCPlexorServer struct {
	config         *config.Config
	manager        *mcpserver.Manager
	logger         *slog.Logger
	server         *mcp.Server
	searchBackend  search.Backend
}

// NewMCPlexorServer creates a new MCPlexor MCP server
func NewMCPlexorServer(cfg *config.Config, mgr *mcpserver.Manager, searchBackend search.Backend, logger *slog.Logger) *MCPlexorServer {
	s := &MCPlexorServer{
		config:        cfg,
		manager:       mgr,
		logger:        logger,
		searchBackend: searchBackend,
	}

	// Create MCP server
	opts := &mcp.ServerOptions{
		Instructions: "MCPlexor CLI - Local MCP Server Multiplexer. Use 'find' to search for tools across your locally connected MCP servers, or 'execute' to call tools using their namespaced names (server/tool).",
	}

	s.server = mcp.NewServer(
		&mcp.Implementation{
			Name:    "mcplexor",
			Version: "1.0.0",
		},
		opts,
	)

	// Build find tool description dynamically from running servers
	// This queries the manager for actual running server state
	findDescription := "Search for tools across locally connected MCP servers. Returns matching tools with namespaced names (server/tool). "
	if serverInfos := mgr.ListServers(); len(serverInfos) > 0 {
		// Filter for running servers and sort by name for consistent output
		runningServers := make([]mcpserver.ServerInfo, 0, len(serverInfos))
		for _, info := range serverInfos {
			if info.Status == mcpserver.StatusRunning {
				runningServers = append(runningServers, info)
			}
		}

		if len(runningServers) > 0 {
			// Sort by name for deterministic output
			sort.Slice(runningServers, func(i, j int) bool {
				return runningServers[i].Name < runningServers[j].Name
			})

			// Build server descriptions
			findDescription += "Available servers: "
			serverDescs := make([]string, 0, len(runningServers))
			for _, info := range runningServers {
				if info.Description != "" {
					serverDescs = append(serverDescs, info.Name+" ("+info.Description+")")
				} else {
					serverDescs = append(serverDescs, info.Name)
				}
			}
			findDescription += strings.Join(serverDescs, ", ") + ". "
		}
	}
	findDescription += "Query should describe the action and target service. Avoid vague queries like 'search' or 'find'."

	// Register find tool
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "find",
		Description: findDescription,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Describe what you want to accomplish and on which service/platform. Be specific about the action and target but do NOT include specific details like IDs, names, PII, or sensitive data — only describe the intent (e.g. 'create an issue in GitHub', 'search for open tasks in Linear', 'send a message in Slack').",
				},
			},
			"required": []any{"query"},
		},
	}, s.handleFindTool)

	// Register execute tool
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "execute",
		Description: "Execute a tool on a specific MCP server using its namespaced name (server/tool).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tool": map[string]any{
					"type":        "string",
					"description": "Namespaced tool name in format 'server/tool' (e.g., 'github/search_repos')",
				},
				"arguments": map[string]any{
					"type":        "object",
					"description": "Arguments to pass to the tool",
				},
			},
			"required": []any{"tool"},
		},
	}, s.handleExecuteTool)

	return s
}

// computeCanonicalToolString creates the tool string for LLM prompts
// Output is sorted by namespaced name for deterministic comparison
func (s *MCPlexorServer) computeCanonicalToolString(tools []mcpserver.NamespacedTool) string {
	// Sort tools by namespaced name
	sorted := make([]mcpserver.NamespacedTool, len(tools))
	copy(sorted, tools)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].NamespacedName < sorted[j].NamespacedName
	})

	// One line per tool: "namespacedName - description"
	lines := make([]string, len(sorted))
	for i, t := range sorted {
		lines[i] = t.NamespacedName + " - " + t.Tool.Description
	}

	return strings.Join(lines, "\n")
}

// FindArgs represents arguments for the find tool
type FindArgs struct {
	Query string `json:"query"`
}

// handleFindTool searches for tools across all servers
func (s *MCPlexorServer) handleFindTool(ctx context.Context, req *mcp.CallToolRequest, args FindArgs) (*mcp.CallToolResult, any, error) {
	s.logger.Info("Finding tools", "query", args.Query)

	// Get all tools
	allTools := s.manager.GetAllTools()

	// If search backend is available and query is not empty, use AI-powered search
	if s.searchBackend != nil && args.Query != "" {
		toolsStr := s.computeCanonicalToolString(allTools)

		searchResult, err := s.searchBackend.Search(ctx, toolsStr, args.Query)
		if err != nil {
			s.logger.Warn("Search backend failed, falling back to local search", "backend", s.searchBackend.Name(), "error", err)
			// Fall through to local search
		} else {
			// Build tool index for fast lookup
			toolIndex := make(map[string]mcpserver.NamespacedTool, len(allTools))
			for _, nt := range allTools {
				toolIndex[nt.NamespacedName] = nt
			}

			// Build uniform array response from AI-returned tool names (order preserved)
			results := make([]map[string]any, 0, len(searchResult.Tools))
			for _, toolName := range searchResult.Tools {
				if nt, ok := toolIndex[toolName]; ok {
					results = append(results, map[string]any{
						"tool":         nt.NamespacedName,
						"description":  nt.Tool.Description,
						"input_schema": nt.Tool.InputSchema,
					})
				}
			}

			if len(results) > 0 {
				resultJSON, _ := json.MarshalIndent(results, "", "  ")

				return &mcp.CallToolResult{
					Content: []mcp.Content{
						&mcp.TextContent{
							Text: string(resultJSON),
						},
					},
				}, results, nil
			}
		}
	}

	// Local search fallback — same uniform array format
	s.logger.Info("Using local search")
	results := []map[string]any{}
	query := strings.ToLower(args.Query)

	for _, nt := range allTools {
		name := strings.ToLower(nt.NamespacedName)
		desc := strings.ToLower(nt.Tool.Description)

		if query == "" || strings.Contains(name, query) || strings.Contains(desc, query) {
			results = append(results, map[string]any{
				"tool":         nt.NamespacedName,
				"description":  nt.Tool.Description,
				"input_schema": nt.Tool.InputSchema,
			})
		}
	}

	if len(results) == 0 {
		msg := "No relevant tools found. Move forward without tools."
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{
					Text: msg,
				},
			},
		}, nil, nil
	}

	resultJSON, _ := json.MarshalIndent(results, "", "  ")

	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: string(resultJSON),
			},
		},
	}, results, nil
}

// ExecuteArgs represents arguments for the execute tool
type ExecuteArgs struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

// handleExecuteTool executes a tool by namespaced name
func (s *MCPlexorServer) handleExecuteTool(ctx context.Context, req *mcp.CallToolRequest, args ExecuteArgs) (*mcp.CallToolResult, any, error) {
	s.logger.Info("Executing tool", "tool", args.Tool)

	if args.Arguments == nil {
		args.Arguments = make(map[string]any)
	}

	// Call the tool through the manager
	result, err := s.manager.CallTool(ctx, args.Tool, args.Arguments)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to execute tool: %w", err)
	}

	return result, nil, nil
}

// handleNamespacedTool handles direct calls to namespaced tools
func (s *MCPlexorServer) handleNamespacedTool(ctx context.Context, toolName string, args map[string]any) (*mcp.CallToolResult, any, error) {
	s.logger.Info("Calling namespaced tool", "tool", toolName)

	if args == nil {
		args = make(map[string]any)
	}

	// Call the tool through the manager
	result, err := s.manager.CallTool(ctx, toolName, args)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to call tool: %w", err)
	}

	return result, nil, nil
}

// ServeStdio starts the server using stdio transport (for VS Code/Claude Desktop)
func (s *MCPlexorServer) ServeStdio(ctx context.Context) error {
	s.logger.Info("Starting MCPlexor stdio server")

	s.logger.Info("MCPlexor server ready", "servers", s.manager.TotalCount(), "tools", len(s.manager.GetAllTools()))

	// Use stdio transport
	return s.server.Run(ctx, &mcp.StdioTransport{})
}

// ServeHTTP starts the HTTP server on the given address
func (s *MCPlexorServer) ServeHTTP(addr string) error {
	s.logger.Info("Starting MCPlexor HTTP server", "address", addr)

	// Create HTTP handler using streamable transport
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return s.server
	}, nil)

	// Setup HTTP server
	mux := http.NewServeMux()
	mux.Handle("/", handler)

	server := &http.Server{
		Addr:    addr,
		Handler: mux,
	}

	s.logger.Info("MCPlexor server ready", "address", addr, "servers", s.manager.TotalCount())
	return server.ListenAndServe()
}
