package oauth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// newFileStore returns a store that never touches the OS keychain.
func newFileStore(t *testing.T) *TokenStore {
	t.Helper()
	return &TokenStore{filePath: filepath.Join(t.TempDir(), "oauth-tokens.json")}
}

func TestFileTokenStoreSaveGetDeleteAndPermissions(t *testing.T) {
	store := newFileStore(t)

	serverURL := "https://mcp.example.com/mcp"
	tok := &oauth2.Token{
		AccessToken:  "access-1",
		RefreshToken: "refresh-1",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour).Round(time.Second),
	}
	meta := ClientMetadata{
		TokenEndpoint: "https://auth.example.com/token",
		ClientID:      "client-123",
		ClientSecret:  "secret-456",
	}

	if err := store.SaveToken(serverURL, tok, meta); err != nil {
		t.Fatalf("SaveToken failed: %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(store.filePath)
		if err != nil {
			t.Fatalf("Stat failed: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Fatalf("expected 0600 permissions, got %o", perm)
		}
	}

	stored, err := store.GetStoredToken(serverURL)
	if err != nil {
		t.Fatalf("GetStoredToken failed: %v", err)
	}
	if stored.AccessToken != "access-1" || stored.RefreshToken != "refresh-1" || stored.ClientMetadata != meta {
		t.Fatalf("unexpected stored token: %+v", stored)
	}

	if err := store.DeleteToken(serverURL); err != nil {
		t.Fatalf("DeleteToken failed: %v", err)
	}
	if _, err := store.GetStoredToken(serverURL); err == nil {
		t.Fatal("expected error after deleting token")
	}
}

// TestOAuth2ConfigUsesSingleAuthMethod guards against sending client credentials both as a
// Basic auth header and as client_id in the body, which Linear rejects with
// "Client must not use multiple authentication methods".
func TestOAuth2ConfigUsesSingleAuthMethod(t *testing.T) {
	for _, tc := range []struct {
		name   string
		secret string
	}{
		{"public client", ""},
		{"confidential client", "s3cret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				_, _, hasBasic := r.BasicAuth()
				inBody := r.PostForm.Get("client_id") != ""
				if hasBasic && inBody {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":"invalid_request","error_description":"Client must not use multiple authentication methods"}`)
					return
				}
				if !hasBasic && !inBody {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"access_token":"at","token_type":"Bearer","expires_in":3600}`)
			}))
			defer ts.Close()

			cfg := ClientMetadata{TokenEndpoint: ts.URL, ClientID: "cid", ClientSecret: tc.secret}.OAuth2Config()
			cfg.RedirectURL = "http://127.0.0.1:8085/callback"
			tok, err := cfg.Exchange(context.Background(), "code", oauth2.VerifierOption("verifier"))
			if err != nil {
				t.Fatalf("Exchange failed: %v", err)
			}
			if tok.AccessToken != "at" {
				t.Fatalf("AccessToken = %q, want %q", tok.AccessToken, "at")
			}
		})
	}
}

// TestValidTokenRefreshesOnceUnderConcurrency checks that concurrent requests with an expired
// token share a single refresh, so a rotating refresh token is never presented twice.
func TestValidTokenRefreshesOnceUnderConcurrency(t *testing.T) {
	var refreshes atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("refresh_token") != "rt-1" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"invalid_grant"}`)
			return
		}
		refreshes.Add(1)
		time.Sleep(50 * time.Millisecond) // widen the race window
		fmt.Fprint(w, `{"access_token":"fresh","token_type":"Bearer","expires_in":3600,"refresh_token":"rt-2"}`)
	}))
	defer ts.Close()

	store := newFileStore(t)
	serverURL := "https://mcp.example.com/mcp"
	expired := &oauth2.Token{AccessToken: "stale", RefreshToken: "rt-1", TokenType: "Bearer", Expiry: time.Now().Add(-time.Hour)}
	if err := store.SaveToken(serverURL, expired, ClientMetadata{TokenEndpoint: ts.URL, ClientID: "cid"}); err != nil {
		t.Fatalf("SaveToken failed: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := store.ValidToken(context.Background(), serverURL)
			if err != nil || tok == nil || tok.AccessToken != "fresh" {
				t.Errorf("ValidToken = (%v, %v), want fresh token", tok, err)
			}
		}()
	}
	wg.Wait()

	if n := refreshes.Load(); n != 1 {
		t.Fatalf("token endpoint refreshed %d times, want 1", n)
	}
	stored, err := store.GetStoredToken(serverURL)
	if err != nil {
		t.Fatalf("GetStoredToken failed: %v", err)
	}
	if stored.AccessToken != "fresh" || stored.RefreshToken != "rt-2" || stored.TokenEndpoint != ts.URL {
		t.Fatalf("refreshed token not persisted with metadata: %+v", stored)
	}
}

func TestValidTokenBacksOffAfterFailedRefresh(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_grant"}`)
	}))
	defer ts.Close()

	store := newFileStore(t)
	serverURL := "https://mcp.example.com/mcp"
	expired := &oauth2.Token{AccessToken: "stale", RefreshToken: "revoked", Expiry: time.Now().Add(-time.Hour)}
	if err := store.SaveToken(serverURL, expired, ClientMetadata{TokenEndpoint: ts.URL, ClientID: "cid"}); err != nil {
		t.Fatalf("SaveToken failed: %v", err)
	}

	if _, err := store.ValidToken(context.Background(), serverURL); err == nil {
		t.Fatal("expected refresh error")
	}
	if tok, err := store.ValidToken(context.Background(), serverURL); tok != nil || err != nil {
		t.Fatalf("second call = (%v, %v), want (nil, nil) during backoff", tok, err)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("token endpoint called %d times, want 1", n)
	}
}
