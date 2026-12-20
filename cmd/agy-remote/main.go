package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kevindiu/agy-remote/internal/acp"
	"github.com/kevindiu/agy-remote/internal/clihelper"
	"github.com/kevindiu/agy-remote/internal/config"
	"github.com/kevindiu/agy-remote/internal/push"
	"github.com/kevindiu/agy-remote/internal/session"
	"github.com/kevindiu/agy-remote/internal/store"
	"github.com/kevindiu/agy-remote/internal/tools"
	"github.com/kevindiu/agy-remote/internal/transport"
	"github.com/kevindiu/agy-remote/web"
	"github.com/kevindiu/agy-remote/internal/workspace"
	"tailscale.com/tsnet"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(runHealthcheck())
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to connect postgres", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		logger.Error("failed to migrate postgres", "err", err)
		os.Exit(1)
	}
	if err := st.ResetInterruptedSessions(ctx); err != nil {
		logger.Warn("failed to reset interrupted session statuses", "err", err)
	}

	notifier := push.NewNotifier(st, cfg.VAPIDSubject, cfg.PushWebhookURL, logger)
	if err := notifier.EnsureKeys(ctx); err != nil {
		logger.Error("failed to initialize VAPID keys", "err", err)
		os.Exit(1)
	}

	wsMgr, err := workspace.NewManager(cfg.WorkspacesDir)
	if err != nil {
		logger.Error("failed to initialize workspace manager", "err", err)
		os.Exit(1)
	}

	acpClient := acp.NewClient(cfg.AgyBin, cfg.ProcessPerSes, logger)
	hub := session.NewHub(acpClient, st, notifier, logger)

	toolsMgr := tools.NewManager(cfg.MiseBin)
	toolsMgr.OnJobUpdate = func(job tools.Job) {
		hub.BroadcastGlobal(session.WSMessage{
			Type: "tools_job_update",
			Job:  job,
		})
	}
	go func() {
		rctx, rcancel := context.WithTimeout(ctx, 20*time.Second)
		defer rcancel()
		if job, started, err := toolsMgr.RestoreMissing(rctx); err != nil {
			logger.Warn("mise auto-restore check failed", "err", err)
		} else if started {
			logger.Info("mise auto-restore started", "jobId", job.ID, "target", job.Target)
		}
	}()

	cli := clihelper.New(cfg.AgyBin)

	// Start ACP subprocess asynchronously / non-fatally so first-time headless login UI still loads.
	startCtx, startCancel := context.WithTimeout(ctx, 20*time.Second)
	if err := acpClient.Start(startCtx); err != nil {
		logger.Warn("acp did not start yet (waiting for login or retry)", "err", err)
	} else {
		syncCtx, syncCancel := context.WithTimeout(ctx, 10*time.Second)
		if serr := hub.SyncSessions(syncCtx); serr != nil {
			logger.Warn("initial session sync failed", "err", serr)
		}
		syncCancel()
	}
	startCancel()
	defer func() {
		hub.MarkShuttingDown()
		_ = acpClient.Stop()
	}()

	staticFS, err := web.DistFS()
	if err != nil {
		logger.Error("failed to load embedded web assets", "err", err)
		os.Exit(1)
	}

	var whoIs transport.WhoIsFunc
	var tsSrv *tsnet.Server
	var ln net.Listener
	var healthSrv *http.Server

	if cfg.TailscaleMode == "tsnet" {
		if err := os.MkdirAll(cfg.TSStateDir, 0o700); err != nil {
			logger.Error("failed to create tsnet state dir", "err", err)
			os.Exit(1)
		}
		tsSrv = &tsnet.Server{
			Hostname: cfg.TSHostname,
			Dir:      cfg.TSStateDir,
			AuthKey:  cfg.TSAuthKey,
			Logf: func(format string, args ...any) {
				logger.Debug("tsnet: " + fmt.Sprintf(format, args...))
			},
		}
		defer func() { _ = tsSrv.Close() }()

		lc, err := tsSrv.LocalClient()
		if err != nil {
			logger.Error("tsnet local client failed", "err", err)
			os.Exit(1)
		}
		whoIs = func(wctx context.Context, remoteAddr string) (string, error) {
			res, err := lc.WhoIs(wctx, remoteAddr)
			if err != nil {
				return "", err
			}
			if res.UserProfile == nil {
				return "", errors.New("no user profile")
			}
			return res.UserProfile.LoginName, nil
		}
		ln, err = tsSrv.ListenTLS("tcp", ":443")
		if err != nil {
			logger.Error("tsnet ListenTLS failed", "err", err)
			os.Exit(1)
		}
		logger.Info("listening via embedded tsnet TLS", "hostname", cfg.TSHostname)
	} else {
		ln, err = net.Listen("tcp", cfg.ListenAddr)
		if err != nil {
			logger.Error("listen failed", "addr", cfg.ListenAddr, "err", err)
			os.Exit(1)
		}
		logger.Info("listening", "mode", cfg.TailscaleMode, "addr", cfg.ListenAddr)
	}

	hmacKey, err := loadSessionHMACKey(ctx, st, cfg.SessionSecret)
	if err != nil {
		logger.Error("failed to initialize session signing key", "err", err)
		os.Exit(1)
	}

	auth := transport.NewAuthenticator(cfg, whoIs, hmacKey)
	srv := transport.NewServer(cfg, st, acpClient, hub, notifier, cli, wsMgr, toolsMgr, auth, staticFS, logger)
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// In tsnet mode, also serve unauthenticated /api/health on loopback for Docker healthcheck.
	if cfg.TailscaleMode == "tsnet" {
		hmux := http.NewServeMux()
		hmux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
			pctx, pcancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer pcancel()
			if err := st.Ping(pctx); err != nil {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
		healthSrv = &http.Server{
			Addr:              cfg.HealthListenAddr,
			Handler:           hmux,
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			if err := healthSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Warn("loopback health server failed", "err", err)
			}
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down gracefully")
		hub.MarkShuttingDown()
	case err := <-errCh:
		if err != nil {
			logger.Error("http server error", "err", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	if healthSrv != nil {
		_ = healthSrv.Shutdown(shutdownCtx)
	}
}

func loadSessionHMACKey(ctx context.Context, st *store.Store, secret string) ([]byte, error) {
	if secret != "" {
		sum := sha256.Sum256([]byte(secret))
		return sum[:], nil
	}
	const kvKey = "session_hmac_key"
	if val, err := st.GetKV(ctx, kvKey); err == nil && val != "" {
		if decoded, derr := base64.StdEncoding.DecodeString(val); derr == nil && len(decoded) >= 32 {
			return decoded, nil
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := st.SetKV(ctx, kvKey, base64.StdEncoding.EncodeToString(key)); err != nil {
		return nil, err
	}
	return key, nil
}

func runHealthcheck() int {
	cfg := config.Load()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(cfg.HealthURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck returned %d\n", resp.StatusCode)
		return 1
	}
	return 0
}
