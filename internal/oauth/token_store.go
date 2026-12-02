package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

const (
	keyringService = "mcplexor-oauth"
)

// TokenStore manages OAuth tokens with keychain storage (+ file fallback)
type TokenStore struct {
	filePath string // Fallback file path
}

// StoredToken represents token data for JSON serialization
type StoredToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type"`
	Expiry       time.Time `json:"expiry,omitempty"`
}

// NewTokenStore creates a new token store
// Uses OS keychain when available, falls back to file storage
func NewTokenStore(configDir string) (*TokenStore, error) {
	// Ensure config directory exists
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %w", err)
	}

	return &TokenStore{
		filePath: filepath.Join(configDir, "oauth-tokens.json"),
	}, nil
}

// SaveToken stores a token for a server
func (s *TokenStore) SaveToken(serverURL string, token *oauth2.Token) error {
	data := &StoredToken{
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		TokenType:    token.TokenType,
		Expiry:       token.Expiry,
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal token: %w", err)
	}

	// Try keyring first
	err = keyring.Set(keyringService, serverURL, string(jsonData))
	if err == nil {
		return nil
	}

	// Keyring failed (not available or error), fall back to file
	return s.saveToFile(serverURL, data)
}

// GetToken retrieves a token for a server
func (s *TokenStore) GetToken(serverURL string) (*oauth2.Token, error) {
	// Try keyring first
	jsonData, err := keyring.Get(keyringService, serverURL)
	if err == nil {
		var stored StoredToken
		if err := json.Unmarshal([]byte(jsonData), &stored); err != nil {
			return nil, fmt.Errorf("failed to unmarshal token: %w", err)
		}
		return &oauth2.Token{
			AccessToken:  stored.AccessToken,
			RefreshToken: stored.RefreshToken,
			TokenType:    stored.TokenType,
			Expiry:       stored.Expiry,
		}, nil
	}

	// Keyring failed, try file
	return s.getFromFile(serverURL)
}

// DeleteToken removes a token for a server
func (s *TokenStore) DeleteToken(serverURL string) error {
	// Try keyring first (ignore errors)
	_ = keyring.Delete(keyringService, serverURL)

	// Also remove from file
	return s.deleteFromFile(serverURL)
}

// File-based fallback methods

func (s *TokenStore) saveToFile(serverURL string, token *StoredToken) error {
	// Load existing tokens
	tokens := make(map[string]*StoredToken)
	if data, err := os.ReadFile(s.filePath); err == nil {
		if err := json.Unmarshal(data, &tokens); err != nil {
			// Log warning but continue - we'll overwrite the corrupted file
			fmt.Fprintf(os.Stderr, "Warning: corrupted token store, will be overwritten: %v\n", err)
			tokens = make(map[string]*StoredToken)
		}
	}

	// Add/update token
	tokens[serverURL] = token

	// Save
	data, err := json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal tokens: %w", err)
	}

	return os.WriteFile(s.filePath, data, 0600)
}

func (s *TokenStore) getFromFile(serverURL string) (*oauth2.Token, error) {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return nil, fmt.Errorf("no token found for %s", serverURL)
	}

	var tokens map[string]*StoredToken
	if err := json.Unmarshal(data, &tokens); err != nil {
		return nil, fmt.Errorf("failed to parse tokens file: %w", err)
	}

	stored, ok := tokens[serverURL]
	if !ok {
		return nil, fmt.Errorf("no token found for %s", serverURL)
	}

	return &oauth2.Token{
		AccessToken:  stored.AccessToken,
		RefreshToken: stored.RefreshToken,
		TokenType:    stored.TokenType,
		Expiry:       stored.Expiry,
	}, nil
}

func (s *TokenStore) deleteFromFile(serverURL string) error {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		return nil // File doesn't exist, nothing to delete
	}

	var tokens map[string]*StoredToken
	if err := json.Unmarshal(data, &tokens); err != nil {
		return err
	}

	delete(tokens, serverURL)

	data, err = json.MarshalIndent(tokens, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(s.filePath, data, 0600)
}

// CreateTokenSource creates an auto-refreshing token source
// It automatically saves refreshed tokens back to storage
func (s *TokenStore) CreateTokenSource(serverURL string, config *oauth2.Config, token *oauth2.Token) oauth2.TokenSource {
	// Wrap the token source to save refreshed tokens
	return oauth2.ReuseTokenSource(token, &savingTokenSource{
		store:     s,
		serverURL: serverURL,
		config:    config,
		token:     token,
	})
}

// savingTokenSource wraps oauth2.TokenSource to save refreshed tokens
type savingTokenSource struct {
	store     *TokenStore
	serverURL string
	config    *oauth2.Config
	token     *oauth2.Token
}

func (s *savingTokenSource) Token() (*oauth2.Token, error) {
	// Get a fresh token (oauth2 will refresh if needed)
	newToken, err := s.config.TokenSource(context.Background(), s.token).Token()
	if err != nil {
		return nil, err
	}

	// If token was refreshed, save it
	if newToken.AccessToken != s.token.AccessToken {
		if err := s.store.SaveToken(s.serverURL, newToken); err != nil {
			// Log but don't fail - token is still usable
			fmt.Fprintf(os.Stderr, "Warning: failed to save refreshed token: %v\n", err)
		}
		s.token = newToken
	}

	return newToken, nil
}
