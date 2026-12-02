//go:build mcp_go_client_oauth

package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	mcpoauth "github.com/docker/mcp-gateway-oauth-helpers"
	"golang.org/x/oauth2"

	oauthstore "github.com/arustagi101/mcplexor/internal/oauth"
)

var tokenStore *oauthstore.TokenStore

func init() {
	// Initialize token store
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return
	}
	configDir := filepath.Join(homeDir, ".mcplexor")
	tokenStore, _ = oauthstore.NewTokenStore(configDir)
}

// slogAdapter adapts slog.Logger to mcpoauth.Logger interface
type slogAdapter struct {
	logger *slog.Logger
}

func (a *slogAdapter) Infof(format string, args ...any) {
	a.logger.Info(fmt.Sprintf(format, args...))
}

func (a *slogAdapter) Warnf(format string, args ...any) {
	a.logger.Warn(fmt.Sprintf(format, args...))
}

func (a *slogAdapter) Debugf(format string, args ...any) {
	a.logger.Debug(fmt.Sprintf(format, args...))
}

type oauthRoundTripper struct {
	base   http.RoundTripper
	logger *slog.Logger
}

func (t *oauthRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	reqCopy := req.Clone(req.Context())
	serverURL := NormalizeServerURL(reqCopy.URL.String())

	// Check if we have a cached token first
	if tokenStore != nil {
		if token, err := tokenStore.GetToken(serverURL); err == nil && token.Valid() {
			t.logger.Debug("Using cached OAuth token", "url", serverURL)
			token.SetAuthHeader(reqCopy)
		} else {
			t.logger.Debug("No cached token, proceeding without auth", "url", serverURL)
		}
	}

	resp, err := t.base.RoundTrip(reqCopy)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		t.logger.Warn("Received 401 Unauthorized, no valid OAuth token found", "url", serverURL)
		return nil, fmt.Errorf("authentication required for %s\n"+
			"Go to the servers view and press 'A' to authenticate\n"+
			"Or add token manually to config:\n"+
			"  \"headers\": {\"Authorization\": \"Bearer YOUR_TOKEN\"}", serverURL)
	}

	return resp, nil
}

// createOAuthTransport creates an HTTP transport that handles OAuth flows automatically
// This is only called when no Authorization header is provided, as a fallback
// It tries to connect normally first, and only triggers OAuth on 401 Unauthorized
func createOAuthTransport(base http.RoundTripper, logger *slog.Logger) (http.RoundTripper, error) {
	if base == nil {
		base = http.DefaultTransport
	}
	return &oauthRoundTripper{
		base:   base,
		logger: logger,
	}, nil
}

// AuthenticateServer performs OAuth authentication for a server using OAuth DCR
// This is meant to be called manually from CLI/TUI commands
func AuthenticateServer(serverURL string, clientID string, logger *slog.Logger) error {
	// Normalize the server URL for consistent token storage
	serverURL = NormalizeServerURL(serverURL)

	ctx := context.Background()

	// Attach logger to context for the OAuth helpers
	ctx = mcpoauth.WithLogger(ctx, &slogAdapter{logger: logger})

	logger.Info("Discovering OAuth requirements", "server", serverURL)

	// Step 1: Discover OAuth requirements from the server
	discovery, err := mcpoauth.DiscoverOAuthRequirements(ctx, serverURL)
	if err != nil {
		return fmt.Errorf("failed to discover OAuth requirements: %w\n"+
			"Server may not support OAuth. Add token manually to config:\n"+
			"  \"headers\": {\"Authorization\": \"Bearer YOUR_TOKEN\"}", err)
	}

	if !discovery.RequiresOAuth {
		return fmt.Errorf("server does not require OAuth authentication")
	}

	logger.Info("OAuth discovery successful",
		"auth_server", discovery.AuthorizationServer,
		"scopes", discovery.Scopes,
		"supports_pkce", discovery.SupportsPKCE)

	var clientSecret string
	var credentials *mcpoauth.ClientCredentials

	// Step 2: Perform Dynamic Client Registration
	// If registration endpoint is available, use DCR
	if discovery.RegistrationEndpoint != "" {
		logger.Info("Performing Dynamic Client Registration")

		// Use localhost callback for CLI
		redirectURI := "http://127.0.0.1:8085/callback"

		// Manually perform DCR to include custom metadata
		credentials, clientSecret, err = performDCRWithMetadata(ctx, discovery, redirectURI, logger)
		if err != nil {
			return fmt.Errorf("failed to register OAuth client: %w", err)
		}

		logger.Info("Client registered successfully", "client_id", credentials.ClientID)
	} else {
		// DCR not supported, check if we have a configured Client ID
		if clientID == "" {
			return fmt.Errorf("server does not support dynamic client registration and no 'clientId' configured.\n" +
				"Please add 'clientId' to your server configuration in config.json")
		}

		logger.Info("Using configured Client ID (DCR not supported)", "client_id", clientID)

		// Manually construct credentials
		// We assume token and authorization endpoints are discovered correctly
		credentials = &mcpoauth.ClientCredentials{
			ClientID:              clientID,
			AuthorizationEndpoint: discovery.AuthorizationEndpoint,
			TokenEndpoint:         discovery.TokenEndpoint,
		}
	}

	// Step 3: Perform OAuth authorization code flow with PKCE
	// Use localhost callback for CLI
	redirectURI := "http://127.0.0.1:8085/callback"
	token, err := performAuthCodeFlow(ctx, credentials, clientSecret, discovery, redirectURI, logger)
	if err != nil {
		return fmt.Errorf("OAuth authorization failed: %w", err)
	}

	// Step 4: Save token
	if tokenStore != nil {
		if err := tokenStore.SaveToken(serverURL, token); err != nil {
			logger.Warn("Failed to save token", "error", err)
		} else {
			logger.Info("Token saved to keychain/file")
		}
	}

	logger.Info("Authentication successful!")
	return nil
}

// ReauthenticateServer clears cached token and re-authenticates
func ReauthenticateServer(serverURL string, clientID string, logger *slog.Logger) error {
	// Normalize the server URL for consistent token storage
	serverURL = NormalizeServerURL(serverURL)

	logger.Info("Clearing cached token", "server", serverURL)

	// Delete existing token
	if tokenStore != nil {
		if err := tokenStore.DeleteToken(serverURL); err != nil {
			logger.Warn("Failed to delete cached token", "error", err)
		}
	}

	// Authenticate again
	return AuthenticateServer(serverURL, clientID, logger)
}

// LogoutServer clears the cached OAuth token for a server
func LogoutServer(serverURL string, logger *slog.Logger) error {
	// Normalize the server URL for consistent token storage
	serverURL = NormalizeServerURL(serverURL)

	logger.Info("Logging out", "server", serverURL)

	if tokenStore == nil {
		return fmt.Errorf("token store not initialized")
	}

	if err := tokenStore.DeleteToken(serverURL); err != nil {
		return fmt.Errorf("failed to delete token: %w", err)
	}

	logger.Info("Logged out successfully")
	return nil
}

// performAuthCodeFlow performs OAuth 2.0 Authorization Code flow with PKCE
func performAuthCodeFlow(
	ctx context.Context,
	credentials *mcpoauth.ClientCredentials,
	clientSecret string,
	discovery *mcpoauth.Discovery,
	redirectURI string,
	logger *slog.Logger,
) (*oauth2.Token, error) {
	// Generate PKCE code verifier and challenge
	codeVerifier, err := generateCodeVerifier()
	if err != nil {
		return nil, fmt.Errorf("failed to generate code verifier: %w", err)
	}
	codeChallenge := generateCodeChallenge(codeVerifier)

	// Generate state for CSRF protection
	state, err := generateState()
	if err != nil {
		return nil, fmt.Errorf("failed to generate state: %w", err)
	}

	// Build authorization URL
	authURL, err := url.Parse(credentials.AuthorizationEndpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid authorization endpoint: %w", err)
	}

	params := url.Values{}
	params.Set("client_id", credentials.ClientID)
	params.Set("response_type", "code")
	params.Set("redirect_uri", redirectURI)
	params.Set("state", state)
	params.Set("code_challenge", codeChallenge)
	params.Set("code_challenge_method", "S256")

	// Add scopes if available
	if len(discovery.Scopes) > 0 {
		params.Set("scope", strings.Join(discovery.Scopes, " "))
	}

	authURL.RawQuery = params.Encode()

	// Start local HTTP server to receive callback
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	listener, err := net.Listen("tcp", "127.0.0.1:8085")
	if err != nil {
		return nil, fmt.Errorf("failed to start callback server: %w", err)
	}

	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			query := r.URL.Query()

			// Check for error
			if errMsg := query.Get("error"); errMsg != "" {
				errDesc := query.Get("error_description")
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprintf(w, "<html><body><h1>Authentication Failed</h1><p>%s: %s</p><p>You can close this window.</p></body></html>", html.EscapeString(errMsg), html.EscapeString(errDesc))
				errCh <- fmt.Errorf("OAuth error: %s - %s", errMsg, errDesc)
				return
			}

			// Verify state
			if query.Get("state") != state {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html><body><h1>Authentication Failed</h1><p>Invalid state parameter</p><p>You can close this window.</p></body></html>")
				errCh <- fmt.Errorf("state mismatch")
				return
			}

			// Get authorization code
			code := query.Get("code")
			if code == "" {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html><body><h1>Authentication Failed</h1><p>No authorization code received</p><p>You can close this window.</p></body></html>")
				errCh <- fmt.Errorf("no authorization code")
				return
			}

			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body><h1>Authentication Successful!</h1><p>You can close this window and return to the CLI.</p></body></html>")
			codeCh <- code
		}),
	}

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		server.Shutdown(shutdownCtx)
	}()

	// Open browser
	logger.Info("Opening browser for authentication...")
	// Removed fmt.Printf calls to avoid messing up TUI

	if err := openBrowser(authURL.String()); err != nil {
		logger.Warn("Failed to open browser", "error", err)
	}

	// Wait for callback with timeout
	select {
	case code := <-codeCh:
		logger.Info("Received authorization code")
		return exchangeCodeForToken(ctx, credentials, clientSecret, code, codeVerifier, redirectURI, logger)
	case err := <-errCh:
		return nil, err
	case <-time.After(5 * time.Minute):
		return nil, fmt.Errorf("authentication timed out - no response received within 5 minutes")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// exchangeCodeForToken exchanges authorization code for access token
func exchangeCodeForToken(
	ctx context.Context,
	credentials *mcpoauth.ClientCredentials,
	clientSecret string,
	code string,
	codeVerifier string,
	redirectURI string,
	logger *slog.Logger,
) (*oauth2.Token, error) {
	// Build token request
	data := url.Values{}
	data.Set("grant_type", "authorization_code")
	data.Set("code", code)
	data.Set("redirect_uri", redirectURI)
	data.Set("client_id", credentials.ClientID)
	data.Set("code_verifier", codeVerifier)

	req, err := http.NewRequestWithContext(ctx, "POST", credentials.TokenEndpoint, strings.NewReader(data.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to create token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	// If client secret is present, use Basic Auth
	if clientSecret != "" {
		req.SetBasicAuth(credentials.ClientID, clientSecret)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	// Read body once
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read token response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token request failed with status %d: %s", resp.StatusCode, string(body))
	}

	var tokenResp struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		RefreshToken string `json:"refresh_token,omitempty"`
		Scope        string `json:"scope,omitempty"`
	}

	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return nil, fmt.Errorf("failed to decode token response: %w", err)
	}

	token := &oauth2.Token{
		AccessToken:  tokenResp.AccessToken,
		TokenType:    tokenResp.TokenType,
		RefreshToken: tokenResp.RefreshToken,
	}

	if tokenResp.ExpiresIn > 0 {
		token.Expiry = time.Now().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	}

	logger.Info("Token exchange successful")
	return token, nil
}

// PKCE helpers

func generateCodeVerifier() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func generateCodeChallenge(verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func generateState() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

// openBrowser opens the default browser to the given URL
func openBrowser(url string) error {
	var cmd string
	var args []string

	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
		args = []string{url}
	case "linux":
		cmd = "xdg-open"
		args = []string{url}
	case "windows":
		cmd = "cmd"
		args = []string{"/c", "start", url}
	default:
		return fmt.Errorf("unsupported platform")
	}

	return exec.Command(cmd, args...).Start()
}

// decodeJSON decodes JSON from a reader
func decodeJSON(r io.Reader, v interface{}) error {
	return json.NewDecoder(r).Decode(v)
}

// NormalizeServerURL normalizes a server URL for consistent token storage keys.
// Removes query string, fragment, and userinfo to get a canonical form.
func NormalizeServerURL(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil {
		return serverURL // Return as-is if parsing fails
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	// Ensure trailing slash consistency - remove trailing slash
	result := u.String()
	return strings.TrimSuffix(result, "/")
}

// performDCRWithMetadata performs Dynamic Client Registration with custom metadata
func performDCRWithMetadata(
	ctx context.Context,
	discovery *mcpoauth.Discovery,
	redirectURI string,
	logger *slog.Logger,
) (*mcpoauth.ClientCredentials, string, error) {
	// Custom metadata for DCR
	metadata := struct {
		ClientName    string   `json:"client_name"`
		ClientURI     string   `json:"client_uri,omitempty"`
		LogoURI       string   `json:"logo_uri,omitempty"`
		Contacts      []string `json:"contacts,omitempty"`
		RedirectURIs  []string `json:"redirect_uris"`
		GrantTypes    []string `json:"grant_types"`
		ResponseTypes []string `json:"response_types"`
		Scope         string   `json:"scope,omitempty"`
	}{
		ClientName:    "MCPlexor",
		ClientURI:     "https://github.com/arustagi101/mcplexor",
		RedirectURIs:  []string{redirectURI},
		GrantTypes:    []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"},
	}

	body, err := json.Marshal(metadata)
	if err != nil {
		return nil, "", fmt.Errorf("failed to marshal DCR request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", discovery.RegistrationEndpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, "", fmt.Errorf("failed to create DCR request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("DCR request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read DCR response: %w", err)
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("DCR failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var dcrResp struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret,omitempty"`
	}

	if err := json.Unmarshal(respBody, &dcrResp); err != nil {
		return nil, "", fmt.Errorf("failed to decode DCR response: %w", err)
	}

	if dcrResp.ClientID == "" {
		return nil, "", fmt.Errorf("DCR response missing client_id")
	}

	return &mcpoauth.ClientCredentials{
		ClientID:              dcrResp.ClientID,
		AuthorizationEndpoint: discovery.AuthorizationEndpoint,
		TokenEndpoint:         discovery.TokenEndpoint,
	}, dcrResp.ClientSecret, nil
}
