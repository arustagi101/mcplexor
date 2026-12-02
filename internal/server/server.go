package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/arustagi101/mcplexor/internal/config"
	mcpserver "github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/arustagi101/mcplexor/internal/search"
)

const maxLocalSearchResults = 15

var stopWords = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "in": {}, "on": {}, "for": {}, "to": {},
	"of": {}, "with": {}, "and": {}, "or": {}, "is": {}, "are": {}, "my": {},
	"please": {}, "want": {}, "need": {}, "use": {}, "do": {}, "i": {}, "me": {},
	"it": {}, "that": {}, "this": {}, "by": {}, "from": {}, "at": {}, "as": {},
	"be": {}, "can": {}, "how": {}, "all": {}, "some": {}, "any": {}, "into": {},
}

// MCPlexorServer is the MCP server that multiplexes multiple upstream MCP servers.
type MCPlexorServer struct {
	config        *config.Config
	manager       *mcpserver.Manager
	logger        *slog.Logger
	server        *mcp.Server
	searchBackend search.Backend
	mu            sync.RWMutex
}

// NewMCPlexorServer creates a new MCPlexor MCP server.
func NewMCPlexorServer(cfg *config.Config, mgr *mcpserver.Manager, searchBackend search.Backend, version string, logger *slog.Logger) *MCPlexorServer {
	if version == "" {
		version = "dev"
	}

	s := &MCPlexorServer{
		config:        cfg,
		manager:       mgr,
		logger:        logger,
		searchBackend: searchBackend,
	}

	opts := &mcp.ServerOptions{
		Instructions: "MCPlexor CLI - Local MCP Server Multiplexer. Use 'find' to search for tools across your locally connected MCP servers, or 'execute' to call tools using their namespaced names (server/tool).",
	}

	s.server = mcp.NewServer(
		&mcp.Implementation{
			Name:    "mcplexor",
			Version: version,
		},
		opts,
	)

	s.RefreshFindTool()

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

// SetSearchBackend updates the active search backend safely (e.g., on config hot-reload).
func (s *MCPlexorServer) SetSearchBackend(backend search.Backend) {
	s.mu.Lock()
	s.searchBackend = backend
	s.mu.Unlock()
}

func (s *MCPlexorServer) getSearchBackend() search.Backend {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.searchBackend
}

// RefreshFindTool rebuilds and re-registers the 'find' tool description from currently running servers.
func (s *MCPlexorServer) RefreshFindTool() {
	findDescription := "Search for tools across locally connected MCP servers. Returns matching tools with namespaced names (server/tool). "
	if s.manager != nil {
		if serverInfos := s.manager.ListServers(); len(serverInfos) > 0 {
			runningServers := make([]mcpserver.ServerInfo, 0, len(serverInfos))
			for _, info := range serverInfos {
				if info.Status == mcpserver.StatusRunning {
					runningServers = append(runningServers, info)
				}
			}

			if len(runningServers) > 0 {
				sort.Slice(runningServers, func(i, j int) bool {
					return runningServers[i].Name < runningServers[j].Name
				})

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
	}
	findDescription += "Query should describe the action and target service. Avoid vague queries like 'search' or 'find'."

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
}

// computeCanonicalToolString creates the tool string for LLM prompts.
// Output is sorted by namespaced name for deterministic comparison.
func (s *MCPlexorServer) computeCanonicalToolString(tools []mcpserver.NamespacedTool) string {
	sorted := make([]mcpserver.NamespacedTool, len(tools))
	copy(sorted, tools)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].NamespacedName < sorted[j].NamespacedName
	})

	lines := make([]string, len(sorted))
	for i, t := range sorted {
		lines[i] = t.NamespacedName + " - " + t.Tool.Description
	}

	return strings.Join(lines, "\n")
}

// FindArgs represents arguments for the find tool.
type FindArgs struct {
	Query string `json:"query"`
}

// handleFindTool searches for tools across all servers.
func (s *MCPlexorServer) handleFindTool(ctx context.Context, req *mcp.CallToolRequest, args FindArgs) (*mcp.CallToolResult, any, error) {
	s.logger.Info("Finding tools", "query", args.Query)

	allTools := s.manager.GetAllTools()
	backend := s.getSearchBackend()

	// If search backend is available and query is not empty, use AI-powered search
	if backend != nil && strings.TrimSpace(args.Query) != "" {
		toolsStr := s.computeCanonicalToolString(allTools)

		searchResult, err := backend.Search(ctx, toolsStr, args.Query)
		if err != nil {
			s.logger.Warn("Search backend failed, falling back to local search", "backend", backend.Name(), "error", err)
		} else {
			toolIndex := make(map[string]mcpserver.NamespacedTool, len(allTools))
			for _, nt := range allTools {
				toolIndex[nt.NamespacedName] = nt
			}

			results := make([]map[string]any, 0, len(searchResult.Tools))
			for _, toolName := range searchResult.Tools {
				if nt, ok := toolIndex[toolName]; ok {
					results = append(results, toolToResultMap(nt))
				}
			}

			if len(results) > 0 {
				return marshalToolResults(results)
			}
		}
	}

	// Local tokenized keyword search
	s.logger.Info("Using local search")
	serverDescs := make(map[string]string)
	for _, info := range s.manager.ListServers() {
		serverDescs[info.Name] = info.Description
	}

	matched := localSearchTools(allTools, serverDescs, args.Query)
	if len(matched) == 0 {
		msg := "No relevant tools found. Move forward without tools."
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{
					Text: msg,
				},
			},
		}, nil, nil
	}

	results := make([]map[string]any, 0, len(matched))
	for _, nt := range matched {
		results = append(results, toolToResultMap(nt))
	}
	return marshalToolResults(results)
}

func toolToResultMap(nt mcpserver.NamespacedTool) map[string]any {
	return map[string]any{
		"tool":         nt.NamespacedName,
		"description":  nt.Tool.Description,
		"input_schema": nt.Tool.InputSchema,
	}
}

func marshalToolResults(results []map[string]any) (*mcp.CallToolResult, any, error) {
	resultJSON, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal search results: %w", err)
	}
	// structuredContent must be a JSON object per the MCP spec; strict clients
	// (e.g. the TypeScript SDK) reject a bare array, so wrap the results.
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: string(resultJSON),
			},
		},
	}, map[string]any{"tools": results}, nil
}

// localSearchTools performs tokenized keyword search across server names, server descriptions,
// tool names, and tool descriptions, ranking matches by relevance.
func localSearchTools(allTools []mcpserver.NamespacedTool, serverDescs map[string]string, rawQuery string) []mcpserver.NamespacedTool {
	query := strings.ToLower(strings.TrimSpace(rawQuery))
	if query == "" {
		sorted := make([]mcpserver.NamespacedTool, len(allTools))
		copy(sorted, allTools)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].NamespacedName < sorted[j].NamespacedName
		})
		return sorted
	}

	tokens := tokenizeQuery(query)
	if len(tokens) == 0 {
		return nil
	}

	type scoredTool struct {
		tool  mcpserver.NamespacedTool
		score int
	}

	var scored []scoredTool
	for _, nt := range allTools {
		nsLower := strings.ToLower(nt.NamespacedName)
		serverLower := strings.ToLower(nt.ServerName)
		toolNameLower := strings.ToLower(nt.Tool.Name)
		descLower := strings.ToLower(nt.Tool.Description)
		srvDescLower := strings.ToLower(serverDescs[nt.ServerName])

		toolNameTokens := tokenizeIdentifier(nt.Tool.Name)
		serverTokens := tokenizeIdentifier(nt.ServerName)
		descWords := tokenizeIdentifier(nt.Tool.Description)
		srvDescWords := tokenizeIdentifier(serverDescs[nt.ServerName])

		score := 0

		// Exact phrase bonuses
		if matchesSubstring(nsLower, query) {
			score += 10
		}
		if matchesSubstring(descLower, query) {
			score += 5
		}

		matchedTokens := 0
		srvDescScore := 0
		for _, tok := range tokens {
			tokScore := 0

			if containsExact(toolNameTokens, tok) {
				tokScore += 5
			} else if matchesSubstring(toolNameLower, tok) {
				tokScore += 3
			}

			if containsExact(serverTokens, tok) || serverLower == tok {
				tokScore += 4
			} else if matchesSubstring(serverLower, tok) {
				tokScore += 2
			}

			if containsExact(descWords, tok) || matchesSubstring(descLower, tok) {
				tokScore += 2
			}

			if tokScore > 0 {
				matchedTokens++
				score += tokScore
			} else if containsExact(srvDescWords, tok) || matchesSubstring(srvDescLower, tok) {
				// Server descriptions only add context to tools that matched on their own;
				// otherwise one shared word would pull in every tool of that server.
				srvDescScore++
			}
		}

		if score == 0 {
			continue
		}
		score += srvDescScore

		// Bonus when every query keyword matches this tool/server
		if matchedTokens == len(tokens) && len(tokens) > 1 {
			score += 5
		}

		scored = append(scored, scoredTool{tool: nt, score: score})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].tool.NamespacedName < scored[j].tool.NamespacedName
	})

	if len(scored) > maxLocalSearchResults {
		scored = scored[:maxLocalSearchResults]
	}

	out := make([]mcpserver.NamespacedTool, len(scored))
	for i, st := range scored {
		out[i] = st.tool
	}
	return out
}

func tokenizeQuery(query string) []string {
	rawTokens := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	if len(rawTokens) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(rawTokens))
	filtered := make([]string, 0, len(rawTokens))
	for _, tok := range rawTokens {
		tok = strings.ToLower(tok)
		if _, isStop := stopWords[tok]; isStop {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		seen[tok] = struct{}{}
		filtered = append(filtered, tok)
	}

	// If every word was a stop word, fall back to the original tokens
	if len(filtered) == 0 {
		for _, tok := range rawTokens {
			tok = strings.ToLower(tok)
			if _, dup := seen[tok]; dup {
				continue
			}
			seen[tok] = struct{}{}
			filtered = append(filtered, tok)
		}
	}
	return filtered
}

// tokenizeIdentifier splits snake_case, kebab-case, slash-separated, and camelCase identifiers into lowercase tokens.
func tokenizeIdentifier(s string) []string {
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}

	runes := []rune(s)
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(runes[i-1]) {
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	return tokens
}

// minSubstringTokenLen is the shortest query token allowed to match inside a longer word.
// Shorter tokens ("id", "pr", "2") must match a whole word, or they would match almost everything.
const minSubstringTokenLen = 3

func matchesSubstring(text, tok string) bool {
	return len(tok) >= minSubstringTokenLen && text != "" && strings.Contains(text, tok)
}

func containsExact(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

// ExecuteArgs represents arguments for the execute tool.
type ExecuteArgs struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

// handleExecuteTool executes a tool by namespaced name.
func (s *MCPlexorServer) handleExecuteTool(ctx context.Context, req *mcp.CallToolRequest, args ExecuteArgs) (*mcp.CallToolResult, any, error) {
	s.logger.Info("Executing tool", "tool", args.Tool)

	if args.Arguments == nil {
		args.Arguments = make(map[string]any)
	}

	result, err := s.manager.CallTool(ctx, args.Tool, args.Arguments)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to execute tool: %w", err)
	}

	return result, nil, nil
}

// ServeStdio starts the server using stdio transport (for VS Code/Claude Desktop).
func (s *MCPlexorServer) ServeStdio(ctx context.Context) error {
	s.logger.Info("Starting MCPlexor stdio server")
	s.logger.Info("MCPlexor server ready", "servers", s.manager.TotalCount(), "tools", len(s.manager.GetAllTools()))

	return s.server.Run(ctx, &mcp.StdioTransport{})
}

// localOnlyMiddleware protects a local MCP HTTP endpoint from browsers on other sites.
// It rejects requests whose Origin is not localhost (cross-site requests). When the server
// is bound to loopback it also rejects requests whose Host is not localhost: a DNS-rebinding
// page issues same-origin requests (often without an Origin header) carrying its own Host.
func localOnlyMiddleware(next http.Handler, requireLocalHost bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && !isLocalhostOrigin(origin) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if requireLocalHost && !isLocalhostHostPort(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLocalhostOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return isLocalhostName(u.Hostname())
}

// isLocalhostHostPort reports whether a Host header ("host" or "host:port") names localhost.
func isLocalhostHostPort(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport // no port
	}
	return isLocalhostName(strings.Trim(host, "[]"))
}

func isLocalhostName(host string) bool {
	host = strings.ToLower(host)
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// IsLoopbackAddr reports whether a listen address ("host:port") binds only to loopback.
func IsLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ServeHTTP starts the HTTP server on the given address.
func (s *MCPlexorServer) ServeHTTP(addr string) error {
	s.logger.Info("Starting MCPlexor HTTP server", "address", addr)

	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return s.server
	}, nil)

	mux := http.NewServeMux()
	mux.Handle("/", localOnlyMiddleware(handler, IsLoopbackAddr(addr)))

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.logger.Info("MCPlexor server ready", "address", addr, "servers", s.manager.TotalCount())
	return httpServer.ListenAndServe()
}
