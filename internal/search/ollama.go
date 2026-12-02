package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	PROMPT_TEMPLATE = `Based on the user query, identify the relevant tool(s) from the available list.
- If you are confident one tool is the clear match, return ONLY that tool name.
- If multiple tools could be relevant, return them as a comma-separated list ordered by relevance (most relevant first). Only include genuinely relevant tools.
Respond with tool name(s) only, nothing else.

Available Tools:
%s

User Query:
%s`
)

var (
	thinkBlockRe = regexp.MustCompile(`(?is)<think>.*?</think>`)
	listPrefixRe = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s*`)
)

// OllamaBackend uses a local Ollama LLM for tool search.
type OllamaBackend struct {
	baseURL    string
	model      string
	httpClient *http.Client
	logger     *slog.Logger
}

// NewOllamaBackend creates a backend that calls a local Ollama instance.
func NewOllamaBackend(baseURL, model string, logger *slog.Logger) *OllamaBackend {
	return &OllamaBackend{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		model:   model,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
		logger: logger,
	}
}

func (b *OllamaBackend) Name() string { return "ollama" }

// ollamaChatRequest is the request body for the Ollama chat API.
type ollamaChatRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Stream   bool            `json:"stream"`
}

type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ollamaChatResponse is the response body from the Ollama chat API.
type ollamaChatResponse struct {
	Message ollamaMessage `json:"message"`
}

func (b *OllamaBackend) Search(ctx context.Context, toolsStr string, query string) (*SearchResult, error) {
	prompt := fmt.Sprintf(PROMPT_TEMPLATE, toolsStr, query)

	reqBody := ollamaChatRequest{
		Model: b.model,
		Messages: []ollamaMessage{
			{Role: "user", Content: prompt},
		},
		Stream: false,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal ollama request: %w", err)
	}

	endpoint := b.baseURL + "/api/chat"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	b.logger.Info("Calling Ollama", "model", b.model, "url", endpoint)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read ollama response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("ollama error (%d): %s", resp.StatusCode, string(data))
	}

	var chatResp ollamaChatResponse
	if err := json.Unmarshal(data, &chatResp); err != nil {
		return nil, fmt.Errorf("failed to parse ollama response: %w", err)
	}

	raw := chatResp.Message.Content
	b.logger.Debug("Ollama response", "content", raw)

	return &SearchResult{Tools: parseToolNames(raw)}, nil
}

// parseToolNames extracts ordered, deduplicated tool names from an LLM response,
// stripping reasoning blocks (<think>...</think>), markdown list prefixes, backticks, and quotes.
func parseToolNames(raw string) []string {
	cleaned := thinkBlockRe.ReplaceAllString(raw, "")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return nil
	}

	seen := make(map[string]struct{})
	var tools []string

	// Split by newlines first, then commas
	for _, line := range strings.Split(cleaned, "\n") {
		line = listPrefixRe.ReplaceAllString(line, "")
		for _, part := range strings.Split(line, ",") {
			name := strings.TrimSpace(part)
			name = strings.Trim(name, "`\"'")
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if _, exists := seen[name]; exists {
				continue
			}
			seen[name] = struct{}{}
			tools = append(tools, name)
		}
	}

	return tools
}
