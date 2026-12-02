package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"

	"github.com/arustagi101/mcplexor/internal/fsutil"
)

const (
	keyringService = "mcplexor-oauth"

	// refreshRetryDelay is how long a refresh token that just failed is left alone before
	// it is tried again, so every request doesn't hammer the token endpoint after a failure.
	refreshRetryDelay = time.Minute
)

// TokenStore manages OAuth tokens with keychain storage (+ file fallback).
type TokenStore struct {
	filePath   string // Fallback file path
	useKeyring bool
	fileMu     sync.Mutex

	// refreshStates holds one *refreshState per server URL so concurrent requests
	// never refresh the same token more than once.
	refreshStates sync.Map
}

type refreshState struct {
	mu          sync.Mutex
	failedToken string
	failedAt    time.Time
}

// ClientMetadata stores the OAuth client details needed to exchange and refresh tokens.
type ClientMetadata struct {
	TokenEndpoint string `json:"token_endpoint,omitempty"`
	ClientID      string `json:"client_id,omitempty"`
	ClientSecret  string `json:"client_secret,omitempty"`
}

// OAuth2Config builds the oauth2 client config used for both the code exchange and refreshes.
// Client credentials are sent exactly one way: public clients (no secret) identify themselves
// with client_id in the form body; confidential clients use one auth method chosen by
// auto-detection (Basic header first, then form body). Never both at once, which strict
// servers reject with "Client must not use multiple authentication methods".
func (m ClientMetadata) OAuth2Config() *oauth2.Config {
	style := oauth2.AuthStyleAutoDetect
	if m.ClientSecret == "" {
		style = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{
		ClientID:     m.ClientID,
		ClientSecret: m.ClientSecret,
		Endpoint: oauth2.Endpoint{
			TokenURL:  m.TokenEndpoint,
			AuthStyle: style,
		},
	}
}

// StoredToken represents token data (and refresh metadata) for JSON serialization.
type StoredToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type"`
	Expiry       time.Time `json:"expiry,omitempty"`
	ClientMetadata
}

// OAuth2Token converts StoredToken into an *oauth2.Token.
func (t *StoredToken) OAuth2Token() *oauth2.Token {
	return &oauth2.Token{
		AccessToken:  t.AccessToken,
		RefreshToken: t.RefreshToken,
		TokenType:    t.TokenType,
		Expiry:       t.Expiry,
	}
}

func (t *StoredToken) canRefresh() bool {
	return t.RefreshToken != "" && t.TokenEndpoint != "" && t.ClientID != ""
}

// NewTokenStore creates a new token store.
// Uses OS keychain when available, falls back to file storage.
func NewTokenStore(configDir string) (*TokenStore, error) {
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %w", err)
	}

	return &TokenStore{
		filePath:   filepath.Join(configDir, "oauth-tokens.json"),
		useKeyring: true,
	}, nil
}

// SaveToken stores a token for a server along with the OAuth client metadata used to refresh it.
func (s *TokenStore) SaveToken(serverURL string, token *oauth2.Token, meta ClientMetadata) error {
	data := &StoredToken{
		AccessToken:    token.AccessToken,
		RefreshToken:   token.RefreshToken,
		TokenType:      token.TokenType,
		Expiry:         token.Expiry,
		ClientMetadata: meta,
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal token: %w", err)
	}

	if s.useKeyring {
		if err := keyring.Set(keyringService, serverURL, string(jsonData)); err == nil {
			return nil
		}
	}

	return s.saveToFile(serverURL, data)
}

// GetStoredToken retrieves the full stored token (including refresh metadata) for a server.
func (s *TokenStore) GetStoredToken(serverURL string) (*StoredToken, error) {
	if s.useKeyring {
		jsonData, err := keyring.Get(keyringService, serverURL)
		if err == nil {
			var stored StoredToken
			if err := json.Unmarshal([]byte(jsonData), &stored); err != nil {
				return nil, fmt.Errorf("failed to unmarshal token: %w", err)
			}
			return &stored, nil
		}
	}

	return s.getStoredFromFile(serverURL)
}

// ValidToken returns a non-expired access token for a server, refreshing (and persisting)
// it when expired. It returns (nil, nil) when no usable token exists.
//
// Refreshes are serialized per server: concurrent callers wait for the in-flight refresh and
// then reuse its result, so a rotating refresh token is never presented twice.
// Pass an *http.Client via ctx (oauth2.HTTPClient) to control the token request.
func (s *TokenStore) ValidToken(ctx context.Context, serverURL string) (*oauth2.Token, error) {
	if stored, err := s.GetStoredToken(serverURL); err != nil {
		return nil, nil
	} else if tok := stored.OAuth2Token(); tok.Valid() {
		return tok, nil
	}

	v, _ := s.refreshStates.LoadOrStore(serverURL, &refreshState{})
	rs := v.(*refreshState)
	rs.mu.Lock()
	defer rs.mu.Unlock()

	// Re-read under the lock: another request may have refreshed while we waited.
	stored, err := s.GetStoredToken(serverURL)
	if err != nil {
		return nil, nil
	}
	tok := stored.OAuth2Token()
	if tok.Valid() {
		return tok, nil
	}
	if !stored.canRefresh() {
		return nil, nil
	}
	if stored.RefreshToken == rs.failedToken && time.Since(rs.failedAt) < refreshRetryDelay {
		return nil, nil
	}

	fresh, err := stored.OAuth2Config().TokenSource(ctx, tok).Token()
	if err != nil {
		rs.failedToken, rs.failedAt = stored.RefreshToken, time.Now()
		return nil, fmt.Errorf("failed to refresh token: %w", err)
	}
	if fresh.RefreshToken == "" {
		fresh.RefreshToken = stored.RefreshToken // provider did not rotate it
	}
	if err := s.SaveToken(serverURL, fresh, stored.ClientMetadata); err != nil {
		return fresh, fmt.Errorf("refreshed token could not be saved: %w", err)
	}
	return fresh, nil
}

// DeleteToken removes a token for a server.
func (s *TokenStore) DeleteToken(serverURL string) error {
	if s.useKeyring {
		_ = keyring.Delete(keyringService, serverURL)
	}
	return s.deleteFromFile(serverURL)
}

// File-based fallback methods (mutex-protected and written atomically with 0600 permissions)

func (s *TokenStore) saveToFile(serverURL string, token *StoredToken) error {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	tokens := make(map[string]*StoredToken)
	if data, err := os.ReadFile(s.filePath); err == nil {
		if err := json.Unmarshal(data, &tokens); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: corrupted token store, will be overwritten: %v\n", err)
			tokens = make(map[string]*StoredToken)
		}
	}

	tokens[serverURL] = token

	return s.writeTokensFileLocked(tokens)
}

func (s *TokenStore) getStoredFromFile(serverURL string) (*StoredToken, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return nil, fmt.Errorf("no token found for %s", serverURL)
	}

	var tokens map[string]*StoredToken
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, fmt.Errorf("failed to parse tokens file: %w", err)
	}

	stored, ok := tokens[serverURL]
	if !ok || stored == nil {
		return nil, fmt.Errorf("no token found for %s", serverURL)
	}

	return stored, nil
}

func (s *TokenStore) deleteFromFile(serverURL string) error {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()

	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return nil // File doesn't exist, nothing to delete
	}

	var tokens map[string]*StoredToken
	if err := json.Unmarshal(data, &tokens); err != nil {
		return err
	}

	delete(tokens, serverURL)

	return s.writeTokensFileLocked(tokens)
}

func (s *TokenStore) writeTokensFileLocked(tokens map[string]*StoredToken) error {
	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal tokens: %w", err)
	}
	if err := fsutil.WriteFileAtomic(s.filePath, data, 0600); err != nil {
		return fmt.Errorf("failed to save tokens file: %w", err)
	}
	return nil
}
