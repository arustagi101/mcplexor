package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	mcpserver "github.com/arustagi101/mcplexor/internal/mcp/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLocalSearchToolsNaturalLanguage(t *testing.T) {
	tools := []mcpserver.NamespacedTool{
		{
			ServerName:     "github",
			NamespacedName: "github/create_issue",
			Tool:           &mcp.Tool{Name: "create_issue", Description: "Create a new issue in a GitHub repository"},
		},
		{
			ServerName:     "github",
			NamespacedName: "github/search_repos",
			Tool:           &mcp.Tool{Name: "search_repos", Description: "Search repositories on GitHub"},
		},
		{
			ServerName:     "linear",
			NamespacedName: "linear/list_issues",
			Tool:           &mcp.Tool{Name: "list_issues", Description: "List and search open tasks and issues in a Linear workspace"},
		},
		{
			ServerName:     "slack",
			NamespacedName: "slack/postMessage",
			Tool:           &mcp.Tool{Name: "postMessage", Description: "Send a message to a Slack channel"},
		},
	}
	descs := map[string]string{
		"github": "GitHub API integration for repositories, issues, and pull requests",
		"linear": "Linear project management and sprint issue tracking",
		"slack":  "Slack team messaging and channel communication",
	}

	// Natural-language query that previously failed with full-string substring matching
	matches := localSearchTools(tools, descs, "create an issue in GitHub")
	if len(matches) == 0 {
		t.Fatal("expected matches for 'create an issue in GitHub', got none")
	}
	if matches[0].NamespacedName != "github/create_issue" {
		t.Fatalf("expected top match github/create_issue, got %q", matches[0].NamespacedName)
	}

	// camelCase tool name matching
	matches = localSearchTools(tools, descs, "send a message in Slack")
	if len(matches) == 0 || matches[0].NamespacedName != "slack/postMessage" {
		t.Fatalf("expected top match slack/postMessage, got %#v", matches)
	}

	// Empty query returns all tools sorted deterministically
	all := localSearchTools(tools, descs, "")
	if len(all) != len(tools) {
		t.Fatalf("expected all %d tools for empty query, got %d", len(tools), len(all))
	}

	// Unrelated query returns empty
	none := localSearchTools(tools, descs, "deploy kubernetes helm chart")
	if len(none) != 0 {
		t.Fatalf("expected no matches for unrelated query, got %d", len(none))
	}

	// A word that only appears in a server description must not pull in every tool of that server
	if got := localSearchTools(tools, descs, "pull requests weather"); len(got) != 0 {
		t.Fatalf("expected no matches from server description alone, got %#v", got)
	}

	// Short tokens must match whole words, not substrings ("id" is inside "slide", "provide", ...)
	if got := localSearchTools(tools, descs, "id"); len(got) != 0 {
		t.Fatalf("expected no matches for short token 'id', got %#v", got)
	}
}

func TestLocalOnlyMiddleware(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	cases := []struct {
		name             string
		host             string
		origin           string
		requireLocalHost bool
		status           int
	}{
		{"no origin header", "localhost:8080", "", true, http.StatusOK},
		{"localhost origin", "localhost:8080", "http://localhost:3000", true, http.StatusOK},
		{"127.0.0.1 origin", "127.0.0.1:8080", "http://127.0.0.1:8080", true, http.StatusOK},
		{"ipv6 loopback", "[::1]:8080", "http://[::1]:8080", true, http.StatusOK},
		{"external origin rejected", "localhost:8080", "https://evil.example.com", true, http.StatusForbidden},
		{"subdomain trick rejected", "localhost:8080", "https://localhost.evil.com", true, http.StatusForbidden},
		{"malformed origin rejected", "localhost:8080", "not-a-url", true, http.StatusForbidden},
		{"DNS rebinding without origin rejected", "attacker.example:8080", "", true, http.StatusForbidden},
		{"non-loopback bind allows any host", "mybox.lan:8080", "", false, http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			localOnlyMiddleware(ok, tc.requireLocalHost).ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("host %q origin %q: status = %d, want %d", tc.host, tc.origin, rec.Code, tc.status)
			}
		})
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": true,
		"localhost:8080": true,
		"[::1]:8080":     true,
		"0.0.0.0:8080":   false,
		":8080":          false,
		"bad":            false,
	} {
		if got := IsLoopbackAddr(addr); got != want {
			t.Errorf("IsLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestFindResultStructuredContentIsObject(t *testing.T) {
	ctx := context.Background()

	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "find",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args FindArgs) (*mcp.CallToolResult, any, error) {
		return marshalToolResults([]map[string]any{
			toolToResultMap(mcpserver.NamespacedTool{
				ServerName:     "linear",
				NamespacedName: "linear/list_issues",
				Tool:           &mcp.Tool{Name: "list_issues", Description: "List issues"},
			}),
		})
	})

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0.0.1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "find", Arguments: map[string]any{"query": "linear issues"}})
	if err != nil {
		t.Fatalf("call tool: %v", err)
	}

	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("structuredContent must be a JSON object, got %s", raw)
	}
	tools, ok := obj["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("expected tools array with 1 entry, got %s", raw)
	}
}
