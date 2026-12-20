package transport

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kevindiu/agy-remote/internal/config"
)

func TestHTTPHeaderAllowlistAndPasswordCookie(t *testing.T) {
	cfg := config.Config{
		TailscaleMode:         "http",
		TrustProxyHeaders:     true,
		AllowedTailscaleUsers: []string{"user@example.com"},
		AppPassword:           "s3cr3t-pass",
	}
	auth := NewAuthenticator(cfg, nil, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", auth.HandleLogin)
	mux.Handle("GET /api/v1/me", auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := UserFromContext(r.Context())
		writeJSON(w, http.StatusOK, u)
	})))

	// 1. Missing header -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing header, got %d", rec.Code)
	}

	// 2. Wrong user -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Tailscale-User-Login", "stranger@example.com")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong user, got %d", rec.Code)
	}

	// 3. Allowed user without password cookie -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Tailscale-User-Login", "user@example.com")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when password cookie missing, got %d", rec.Code)
	}

	// 4. Login with password -> gets signed cookie
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"password":"s3cr3t-pass"}`))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on login, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie")
	}

	// 5. Allowed user + valid cookie -> 200
	req = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Tailscale-User-Login", "user@example.com")
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid header + cookie, got %d", rec.Code)
	}
}

func TestTsnetWhoIsAllowlist(t *testing.T) {
	cfg := config.Config{
		TailscaleMode:         "tsnet",
		AllowedTailscaleUsers: []string{"alice@ts.net"},
	}
	auth := NewAuthenticator(cfg, func(_ context.Context, addr string) (string, error) {
		if addr == "100.64.0.1:1234" {
			return "alice@ts.net", nil
		}
		return "mallory@ts.net", nil
	}, nil)
	h := auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.RemoteAddr = "100.64.0.1:1234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed tsnet user, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.RemoteAddr = "100.64.0.2:1234"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for disallowed tsnet user, got %d", rec.Code)
	}
}
