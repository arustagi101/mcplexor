package search

import "context"

// SearchResult holds the ordered list of tool names returned by a search backend.
type SearchResult struct {
	Tools []string // Ordered by relevance
}

// Backend abstracts AI-powered tool search so different providers can be swapped in.
type Backend interface {
	Search(ctx context.Context, toolsStr string, query string) (*SearchResult, error)
	Name() string // For logging (e.g. "ollama")
}
