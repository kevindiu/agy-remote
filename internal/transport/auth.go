package transport

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kevindiu/agy-remote/internal/config"
)

const sessionCookieName = "agy_remote_session"

type contextKey int

const userContextKey contextKey = iota

// AuthUser describes the authenticated caller identity.
type AuthUser struct {
	Login  string `json:"login"`
	Method string `json:"method"` // "tsnet" | "tailscale_header" | "password" | "local"
}

func UserFromContext(ctx context.Context) (AuthUser, bool) {
	u, ok := ctx.Value(userContextKey).(AuthUser)
	return u, ok
}

// WhoIsFunc resolves a remote address to a Tailscale user login (injected by tsnet LocalClient).
type WhoIsFunc func(ctx context.Context, remoteAddr string) (string, error)

// Authenticator enforces Tailscale identity and optional APP_PASSWORD cookie verification.
type Authenticator struct {
	cfg      config.Config
	whoIs    WhoIsFunc
	hmacKey  []byte
	ttl      time.Duration
}

func NewAuthenticator(cfg config.Config, whoIs WhoIsFunc, hmacKey []byte) *Authenticator {
	var key []byte
	if len(hmacKey) > 0 {
		key = append([]byte(nil), hmacKey...)
	} else {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}
	return &Authenticator{
		cfg:     cfg,
		whoIs:   whoIs,
		hmacKey: key,
		ttl:     30 * 24 * time.Hour,
	}
}

func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := a.authenticate(r)
		if err != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSON(w, http.StatusUnauthorized, map[string]string{
					"error":   err.Error(),
					"needsPw": strconv.FormatBool(a.cfg.AppPassword != ""),
				})
				return
			}
			// Allow frontend shell to load so the password login screen can render.
			if a.cfg.AppPassword != "" && errors.Is(err, errPasswordRequired) {
				next.ServeHTTP(w, r)
				return
			}
			http.Error(w, "Unauthorized: "+err.Error(), http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

var (
	errForbiddenUser    = errors.New("tailscale user is not allowed")
	errMissingIdentity  = errors.New("missing tailscale identity")
	errPasswordRequired = errors.New("password authentication required")
)

func (a *Authenticator) authenticate(r *http.Request) (AuthUser, error) {
	var tsLogin string
	var method string

	switch a.cfg.TailscaleMode {
	case "tsnet":
		if a.whoIs == nil {
			return AuthUser{}, errMissingIdentity
		}
		login, err := a.whoIs(r.Context(), r.RemoteAddr)
		if err != nil || strings.TrimSpace(login) == "" {
			return AuthUser{}, errMissingIdentity
		}
		tsLogin = login
		method = "tsnet"
		if !a.cfg.IsUserAllowed(tsLogin) {
			return AuthUser{}, errForbiddenUser
		}
	case "http":
		if a.cfg.TrustProxyHeaders {
			tsLogin = strings.TrimSpace(r.Header.Get("Tailscale-User-Login"))
		}
		if len(a.cfg.AllowedTailscaleUsers) > 0 {
			if tsLogin == "" {
				return AuthUser{}, errMissingIdentity
			}
			if !a.cfg.IsUserAllowed(tsLogin) {
				return AuthUser{}, errForbiddenUser
			}
		}
		if tsLogin != "" {
			method = "tailscale_header"
		} else {
			method = "proxy"
		}
	case "local":
		tsLogin = "local"
		method = "local"
	}

	if a.cfg.AppPassword != "" {
		if !a.hasValidCookie(r) {
			return AuthUser{}, errPasswordRequired
		}
		if method == "proxy" || method == "local" {
			method = "password"
		}
	}

	return AuthUser{Login: tsLogin, Method: method}, nil
}

func (a *Authenticator) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if a.cfg.AppPassword == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	expected := sha256.Sum256([]byte(a.cfg.AppPassword))
	got := sha256.Sum256([]byte(req.Password))
	if subtle.ConstantTimeCompare(expected[:], got[:]) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid password"})
		return
	}
	a.setSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *Authenticator) HandleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *Authenticator) setSessionCookie(w http.ResponseWriter, r *http.Request) {
	exp := strconv.FormatInt(time.Now().Add(a.ttl).Unix(), 10)
	sig := a.sign(exp)
	val := base64.RawURLEncoding.EncodeToString([]byte(exp + "." + sig))
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    val,
		Path:     "/",
		MaxAge:   int(a.ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func (a *Authenticator) hasValidCookie(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return false
	}
	expStr, sig, ok := strings.Cut(string(raw), ".")
	if !ok {
		return false
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return false
	}
	expectedSig := a.sign(expStr)
	return subtle.ConstantTimeCompare([]byte(sig), []byte(expectedSig)) == 1
}

func (a *Authenticator) sign(payload string) string {
	mac := hmac.New(sha256.New, a.hmacKey)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
