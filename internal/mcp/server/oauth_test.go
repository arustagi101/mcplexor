package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNormalizeServerURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://mcp.linear.app/mcp/", "https://mcp.linear.app/mcp"},
		{"https://user:pass@mcp.example.com/api?foo=bar#frag", "https://mcp.example.com/api"},
		{"https://mcp.linear.app/mcp", "https://mcp.linear.app/mcp"},
	}
	for _, tc := range cases {
		if got := NormalizeServerURL(tc.in); got != tc.want {
			t.Fatalf("NormalizeServerURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidateAuthURL(t *testing.T) {
	for _, valid := range []string{"https://auth.example.com/authorize", "http://127.0.0.1:8080/auth"} {
		if _, err := validateAuthURL(valid); err != nil {
			t.Fatalf("expected %q to be valid, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"file:///etc/passwd", "javascript:alert(1)", "custom://foo", "https://", "://bad"} {
		if _, err := validateAuthURL(invalid); err == nil {
			t.Fatalf("expected %q to be rejected", invalid)
		}
	}
}

func TestOAuthCallbackHandlerIgnoresFaviconAndHandlesOnce(t *testing.T) {
	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	h := newOAuthCallbackHandler("expected-state", codeCh, errCh)

	// Browser requests /favicon.ico first — must return 404 and NOT fail the OAuth flow
	favReq := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	favRec := httptest.NewRecorder()
	h.ServeHTTP(favRec, favReq)
	if favRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for /favicon.ico, got %d", favRec.Code)
	}
	select {
	case err := <-errCh:
		t.Fatalf("favicon request should not send to errCh, got %v", err)
	default:
	}

	// Valid callback succeeds
	cbReq := httptest.NewRequest(http.MethodGet, "/callback?state=expected-state&code=abc123", nil)
	cbRec := httptest.NewRecorder()
	h.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /callback, got %d", cbRec.Code)
	}
	select {
	case code := <-codeCh:
		if code != "abc123" {
			t.Fatalf("expected code abc123, got %q", code)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for auth code")
	}

	// Duplicate callback must not block
	done := make(chan struct{})
	go func() {
		dupReq := httptest.NewRequest(http.MethodGet, "/callback?state=wrong", nil)
		dupRec := httptest.NewRecorder()
		h.ServeHTTP(dupRec, dupReq)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("duplicate callback request blocked")
	}
}
