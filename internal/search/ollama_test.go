package search

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestParseToolNames(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "comma separated",
			raw:  "github/create_issue, github/list_issues",
			want: []string{"github/create_issue", "github/list_issues"},
		},
		{
			name: "qwen think block and backticks",
			raw:  "<think>\nLet me analyze which tool matches...\n</think>\n`linear/create_issue`, `linear/search_issues`",
			want: []string{"linear/create_issue", "linear/search_issues"},
		},
		{
			name: "multiline numbered markdown list with duplicates",
			raw:  "1. github/create_issue\n2. github/search_repos\n- github/create_issue",
			want: []string{"github/create_issue", "github/search_repos"},
		},
		{
			name: "only think block",
			raw:  "<think>nothing matches</think>   ",
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseToolNames(tc.raw)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("parseToolNames(%q) = %#v, want %#v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestOllamaBackendSearch(t *testing.T) {
	var receivedURL string
	backend := NewOllamaBackend("http://localhost:11434/", "qwen3:8b", testLogger())
	backend.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			receivedURL = r.URL.String()
			body, _ := json.Marshal(ollamaChatResponse{
				Message: ollamaMessage{
					Role:    "assistant",
					Content: "<think>checking tools</think>\ngithub/create_issue, github/list_issues",
				},
			})
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(string(body))),
			}, nil
		}),
	}

	res, err := backend.Search(context.Background(), "github/create_issue - Create an issue", "create an issue in GitHub")
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if receivedURL != "http://localhost:11434/api/chat" {
		t.Fatalf("expected normalized URL http://localhost:11434/api/chat, got %q", receivedURL)
	}
	want := []string{"github/create_issue", "github/list_issues"}
	if !reflect.DeepEqual(res.Tools, want) {
		t.Fatalf("Tools = %#v, want %#v", res.Tools, want)
	}
}

func TestOllamaBackendErrorStatus(t *testing.T) {
	backend := NewOllamaBackend("http://localhost:11434", "missing:latest", testLogger())
	backend.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("model not found")),
			}, nil
		}),
	}

	if _, err := backend.Search(context.Background(), "a/b - desc", "query"); err == nil {
		t.Fatal("expected error for 404 status")
	}
}
