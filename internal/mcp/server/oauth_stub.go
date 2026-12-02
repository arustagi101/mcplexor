//go:build !mcp_go_client_oauth

package server

import (
	"fmt"
	"log/slog"
	"net/http"
)

// createOAuthTransport returns an error when OAuth support is not compiled in
func createOAuthTransport(base http.RoundTripper, logger *slog.Logger) (http.RoundTripper, error) {
	return nil, fmt.Errorf("OAuth support not compiled in. Rebuild with -tags=mcp_go_client_oauth")
}

// AuthenticateServer stub
func AuthenticateServer(serverURL string, clientID string, logger *slog.Logger) error {
	return fmt.Errorf("OAuth support not compiled in. Rebuild with -tags=mcp_go_client_oauth")
}

// ReauthenticateServer stub
func ReauthenticateServer(serverURL string, clientID string, logger *slog.Logger) error {
	return fmt.Errorf("OAuth support not compiled in. Rebuild with -tags=mcp_go_client_oauth")
}

// LogoutServer stub
func LogoutServer(serverURL string, logger *slog.Logger) error {
	return fmt.Errorf("OAuth support not compiled in. Rebuild with -tags=mcp_go_client_oauth")
}
