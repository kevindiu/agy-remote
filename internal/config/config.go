package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds runtime settings loaded from environment variables.
type Config struct {
	TailscaleMode         string // "http" | "tsnet" | "local"
	ListenAddr            string
	TSHostname            string
	TSStateDir            string
	TSAuthKey             string
	TrustProxyHeaders     bool
	AllowedTailscaleUsers []string
	AppPassword           string
	SessionSecret         string

	DatabaseURL string

	WorkspacesDir string
	AgyBin        string
	MiseBin       string
	ProcessPerSes bool

	VAPIDSubject   string
	PushWebhookURL string

	// Derived paths / options
	HealthListenAddr string
	HealthURL        string
}

// Load reads environment variables into a Config with safe defaults.
func Load() Config {
	mode := strings.ToLower(strings.TrimSpace(getenv("TAILSCALE_MODE", "http")))
	if mode != "http" && mode != "tsnet" && mode != "local" {
		mode = "http"
	}

	listenAddr := getenv("LISTEN_ADDR", ":8087")
	healthListenAddr := getenv("HEALTH_LISTEN_ADDR", "127.0.0.1:8087")
	trustProxyDefault := mode == "http"

	var allowedUsers []string
	if raw := strings.TrimSpace(os.Getenv("ALLOWED_TAILSCALE_USERS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if u := strings.ToLower(strings.TrimSpace(part)); u != "" {
				allowedUsers = append(allowedUsers, u)
			}
		}
	}

	wsDir := getenv("WORKSPACES_DIR", "/workspaces")
	if abs, err := filepath.Abs(wsDir); err == nil {
		wsDir = abs
	}

	healthURL := getenv("HEALTH_URL", defaultHealthURL(mode, listenAddr, healthListenAddr))

	return Config{
		TailscaleMode:         mode,
		ListenAddr:            listenAddr,
		TSHostname:            getenv("TS_HOSTNAME", "agy"),
		TSStateDir:            getenv("TS_STATE_DIR", "/data/config/tsnet"),
		TSAuthKey:             strings.TrimSpace(os.Getenv("TS_AUTHKEY")),
		TrustProxyHeaders:     getenvBool("TRUST_PROXY_HEADERS", trustProxyDefault),
		AllowedTailscaleUsers: allowedUsers,
		AppPassword:           os.Getenv("APP_PASSWORD"),
		SessionSecret:         os.Getenv("SESSION_SECRET"),
		DatabaseURL:           strings.TrimSpace(os.Getenv("DATABASE_URL")),
		WorkspacesDir:         wsDir,
		AgyBin:                getenv("AGY_BIN", "agy"),
		MiseBin:               getenv("MISE_BIN", "mise"),
		ProcessPerSes:         getenvBool("AGY_PROCESS_PER_SESSION", false),
		VAPIDSubject:          strings.TrimSpace(os.Getenv("VAPID_SUBJECT")),
		PushWebhookURL:        strings.TrimSpace(os.Getenv("PUSH_WEBHOOK_URL")),
		HealthListenAddr:      healthListenAddr,
		HealthURL:             healthURL,
	}
}

func (c Config) IsUserAllowed(login string) bool {
	if len(c.AllowedTailscaleUsers) == 0 {
		return true
	}
	norm := strings.ToLower(strings.TrimSpace(login))
	if norm == "" {
		return false
	}
	for _, allowed := range c.AllowedTailscaleUsers {
		if norm == allowed {
			return true
		}
	}
	return false
}

func defaultHealthURL(mode, listenAddr, healthListenAddr string) string {
	target := listenAddr
	if mode == "tsnet" {
		target = healthListenAddr
	}
	host, port := "127.0.0.1", "8087"
	if idx := strings.LastIndex(target, ":"); idx >= 0 {
		p := target[idx+1:]
		if p != "" {
			port = p
		}
		h := strings.TrimSpace(target[:idx])
		if h != "" && h != "0.0.0.0" && h != "[::]" && h != "::" {
			host = h
		}
	}
	return "http://" + host + ":" + port + "/api/health"
}

func getenv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getenvBool(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}
