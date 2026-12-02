package server

import (
	"bytes"
	"context"
	"crypto/rand"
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
	"sync"
	"time"

	mcpoauth "github.com/docker/mcp-gateway-oauth-helpers"
	"golang.org/x/oauth2"

	oauthstore "github.com/arustagi101/mcplexor/internal/oauth"
)

var (
	tokenStore      *oauthstore.TokenStore
	oauthHTTPClient = &http.Client{Timeout: 30 * time.Second}
)

func init() {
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

	// Check if we have a cached token (and auto-refresh it if expired and refreshable)
	if tokenStore != nil {
		if token := t.resolveToken(req.Context(), serverURL); token != nil {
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

// resolveToken returns a valid cached token, refreshing it if expired. Refreshes are
// serialized per server inside the token store, so concurrent requests share one refresh.
func (t *oauthRoundTripper) resolveToken(ctx context.Context, serverURL string) *oauth2.Token {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, oauthHTTPClient)
	tok, err := tokenStore.ValidToken(ctx, serverURL)
	if err != nil {
		t.logger.Warn("OAuth token refresh problem", "url", serverURL, "error", err)
	}
	return tok
}

// createOAuthTransport creates an HTTP transport that handles OAuth tokens automatically.
func createOAuthTransport(base http.RoundTripper, logger *slog.Logger) (http.RoundTripper, error) {
	if base == nil {
		base = http.DefaultTransport
	}
	return &oauthRoundTripper{
		base:   base,
		logger: logger,
	}, nil
}

// AuthenticateServer performs OAuth authentication for a server using OAuth DCR.
// This is meant to be called manually from CLI/TUI commands.
func AuthenticateServer(serverURL string, clientID string, logger *slog.Logger) error {
	serverURL = NormalizeServerURL(serverURL)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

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

	redirectURI := "http://127.0.0.1:8085/callback"
	meta := oauthstore.ClientMetadata{TokenEndpoint: discovery.TokenEndpoint, ClientID: clientID}

	// Step 2: Perform Dynamic Client Registration if supported
	if discovery.RegistrationEndpoint != "" {
		logger.Info("Performing Dynamic Client Registration")

		meta.ClientID, meta.ClientSecret, err = registerClient(ctx, discovery.RegistrationEndpoint, redirectURI)
		if err != nil {
			return fmt.Errorf("failed to register OAuth client: %w", err)
		}

		logger.Info("Client registered successfully", "client_id", meta.ClientID)
	} else {
		if clientID == "" {
			return fmt.Errorf("server does not support dynamic client registration and no 'clientId' configured.\n" +
				"Please add 'clientId' to your server configuration in config.json")
		}
		logger.Info("Using configured Client ID (DCR not supported)", "client_id", clientID)
	}

	// Step 3: Perform OAuth authorization code flow with PKCE
	cfg := meta.OAuth2Config()
	cfg.Endpoint.AuthURL = discovery.AuthorizationEndpoint
	cfg.RedirectURL = redirectURI
	cfg.Scopes = discovery.Scopes

	token, err := performAuthCodeFlow(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("OAuth authorization failed: %w", err)
	}

	// Step 4: Save token along with client refresh metadata
	if tokenStore != nil {
		if err := tokenStore.SaveToken(serverURL, token, meta); err != nil {
			logger.Warn("Failed to save token", "error", err)
		} else {
			logger.Info("Token saved to keychain/file")
		}
	}

	logger.Info("Authentication successful!")
	return nil
}

// ReauthenticateServer clears cached token and re-authenticates.
func ReauthenticateServer(serverURL string, clientID string, logger *slog.Logger) error {
	serverURL = NormalizeServerURL(serverURL)

	logger.Info("Clearing cached token", "server", serverURL)

	if tokenStore != nil {
		if err := tokenStore.DeleteToken(serverURL); err != nil {
			logger.Warn("Failed to delete cached token", "error", err)
		}
	}

	return AuthenticateServer(serverURL, clientID, logger)
}

// LogoutServer clears the cached OAuth token for a server.
func LogoutServer(serverURL string, logger *slog.Logger) error {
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

// validateAuthURL ensures an OAuth authorization endpoint uses http or https before launching a browser.
func validateAuthURL(rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid authorization endpoint: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && scheme != "http" {
		return nil, fmt.Errorf("unsupported authorization endpoint scheme %q: must be http or https", parsed.Scheme)
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("invalid authorization endpoint: missing host")
	}
	return parsed, nil
}

// newOAuthCallbackHandler creates the HTTP handler for the OAuth redirect callback.
// It ignores non-/callback requests (such as /favicon.ico) and delivers at most one result.
func newOAuthCallbackHandler(state string, codeCh chan<- string, errCh chan<- error) http.Handler {
	var once sync.Once
	sendCode := func(code string) {
		once.Do(func() {
			codeCh <- code
		})
	}
	sendErr := func(err error) {
		once.Do(func() {
			errCh <- err
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}

		query := r.URL.Query()

		if errMsg := query.Get("error"); errMsg != "" {
			errDesc := query.Get("error_description")
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, "<html><body><h1>Authentication Failed</h1><p>%s: %s</p><p>You can close this window.</p></body></html>", html.EscapeString(errMsg), html.EscapeString(errDesc))
			sendErr(fmt.Errorf("OAuth error: %s - %s", errMsg, errDesc))
			return
		}

		if query.Get("state") != state {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body><h1>Authentication Failed</h1><p>Invalid state parameter</p><p>You can close this window.</p></body></html>")
			sendErr(fmt.Errorf("state mismatch"))
			return
		}

		code := query.Get("code")
		if code == "" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html><body><h1>Authentication Failed</h1><p>No authorization code received</p><p>You can close this window.</p></body></html>")
			sendErr(fmt.Errorf("no authorization code"))
			return
		}

		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html><body><h1>Authentication Successful!</h1><p>You can close this window and return to the CLI.</p></body></html>")
		sendCode(code)
	})
}

// performAuthCodeFlow performs OAuth 2.0 Authorization Code flow with PKCE.
func performAuthCodeFlow(ctx context.Context, cfg *oauth2.Config, logger *slog.Logger) (*oauth2.Token, error) {
	if _, err := validateAuthURL(cfg.Endpoint.AuthURL); err != nil {
		return nil, err
	}

	state, err := generateState()
	if err != nil {
		return nil, fmt.Errorf("failed to generate state: %w", err)
	}
	codeVerifier := oauth2.GenerateVerifier()
	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(codeVerifier))

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	listener, err := net.Listen("tcp", "127.0.0.1:8085")
	if err != nil {
		return nil, fmt.Errorf("failed to start callback server: %w", err)
	}

	srv := &http.Server{
		Handler:           newOAuthCallbackHandler(state, codeCh, errCh),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			select {
			case errCh <- err:
			default:
			}
		}
	}()

	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	logger.Info("Opening browser for authentication...")
	if err := openBrowser(authURL); err != nil {
		logger.Warn("Failed to open browser", "error", err)
	}

	select {
	case code := <-codeCh:
		logger.Info("Received authorization code")
		token, err := cfg.Exchange(context.WithValue(ctx, oauth2.HTTPClient, oauthHTTPClient), code, oauth2.VerifierOption(codeVerifier))
		if err != nil {
			return nil, fmt.Errorf("token exchange failed: %w", err)
		}
		logger.Info("Token exchange successful")
		return token, nil
	case err := <-errCh:
		return nil, err
	case <-time.After(5 * time.Minute):
		return nil, fmt.Errorf("authentication timed out - no response received within 5 minutes")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func generateState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// openBrowser opens the default browser to the given HTTP/HTTPS URL safely without shell interpretation.
func openBrowser(rawURL string) error {
	if _, err := validateAuthURL(rawURL); err != nil {
		return err
	}

	var cmd string
	var args []string

	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
		args = []string{rawURL}
	case "linux":
		cmd = "xdg-open"
		args = []string{rawURL}
	case "windows":
		// Avoid `cmd /c start`, which treats '&' in OAuth query strings as command separators
		cmd = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", rawURL}
	default:
		return fmt.Errorf("unsupported platform")
	}

	return exec.Command(cmd, args...).Start()
}

// NormalizeServerURL normalizes a server URL for consistent token storage keys.
// Removes query string, fragment, and userinfo to get a canonical form.
func NormalizeServerURL(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil {
		return serverURL
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	result := u.String()
	return strings.TrimSuffix(result, "/")
}

// registerClient performs Dynamic Client Registration (RFC 7591) and returns the client ID
// and, if the server issued one anyway, the client secret.
//
// mcplexor registers as a public native client (token_endpoint_auth_method "none", RFC 8252):
// PKCE protects the code exchange, so no client secret needs to be issued or stored.
func registerClient(ctx context.Context, registrationEndpoint, redirectURI string) (clientID, clientSecret string, err error) {
	metadata := struct {
		ClientName              string   `json:"client_name"`
		ClientURI               string   `json:"client_uri,omitempty"`
		RedirectURIs            []string `json:"redirect_uris"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}{
		ClientName:              "MCPlexor",
		ClientURI:               "https://github.com/arustagi101/mcplexor",
		RedirectURIs:            []string{redirectURI},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
	}

	body, err := json.Marshal(metadata)
	if err != nil {
		return "", "", fmt.Errorf("failed to marshal DCR request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", registrationEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("failed to create DCR request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("DCR request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", fmt.Errorf("failed to read DCR response: %w", err)
	}

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("DCR failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var dcrResp struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret,omitempty"`
	}
	if err := json.Unmarshal(respBody, &dcrResp); err != nil {
		return "", "", fmt.Errorf("failed to decode DCR response: %w", err)
	}
	if dcrResp.ClientID == "" {
		return "", "", fmt.Errorf("DCR response missing client_id")
	}

	return dcrResp.ClientID, dcrResp.ClientSecret, nil
}
