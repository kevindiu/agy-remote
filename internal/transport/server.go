package transport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/kevindiu/agy-remote/internal/acp"
	"github.com/kevindiu/agy-remote/internal/clihelper"
	"github.com/kevindiu/agy-remote/internal/config"
	"github.com/kevindiu/agy-remote/internal/push"
	"github.com/kevindiu/agy-remote/internal/session"
	"github.com/kevindiu/agy-remote/internal/store"
	"github.com/kevindiu/agy-remote/internal/tools"
	"github.com/kevindiu/agy-remote/internal/workspace"
)

const (
	maxJSONBody   = 1 << 20  // 1 MiB
	maxPromptBody = 16 << 20 // 16 MiB (allows pasted screenshots)
)

// Server serves REST APIs, multiplexed WebSocket streaming, and the embedded PWA.
type Server struct {
	cfg      config.Config
	store    *store.Store
	acp      *acp.Client
	hub      *session.Hub
	push     *push.Notifier
	cli      *clihelper.Helper
	ws       *workspace.Manager
	tools    *tools.Manager
	auth     *Authenticator
	staticFS fs.FS
	logger   *slog.Logger
}

func NewServer(
	cfg config.Config,
	st *store.Store,
	acpClient *acp.Client,
	hub *session.Hub,
	notifier *push.Notifier,
	cli *clihelper.Helper,
	wsMgr *workspace.Manager,
	toolsMgr *tools.Manager,
	auth *Authenticator,
	staticFS fs.FS,
	logger *slog.Logger,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		cfg:      cfg,
		store:    st,
		acp:      acpClient,
		hub:      hub,
		push:     notifier,
		cli:      cli,
		ws:       wsMgr,
		tools:    toolsMgr,
		auth:     auth,
		staticFS: staticFS,
		logger:   logger,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Unauthenticated health probe & password login endpoints.
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("POST /api/v1/auth/login", s.auth.HandleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.auth.HandleLogout)

	// Protected API routes.
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/me", s.handleMe)

	// Antigravity headless auth helper.
	api.HandleFunc("GET /api/v1/auth/agy/status", s.handleAgyAuthStatus)
	api.HandleFunc("POST /api/v1/auth/agy/start", s.handleAgyAuthStart)
	api.HandleFunc("POST /api/v1/auth/agy/code", s.handleAgyAuthCode)

	// Sessions & ACP control.
	api.HandleFunc("GET /api/v1/sessions", s.handleListSessions)
	api.HandleFunc("POST /api/v1/sessions", s.handleCreateSession)
	api.HandleFunc("GET /api/v1/sessions/{id}", s.handleGetSession)
	api.HandleFunc("PATCH /api/v1/sessions/{id}", s.handlePatchSession)
	api.HandleFunc("DELETE /api/v1/sessions/{id}", s.handleDeleteSession)
	api.HandleFunc("POST /api/v1/sessions/{id}/fork", s.handleForkSession)
	api.HandleFunc("POST /api/v1/sessions/{id}/config", s.handleSetConfig)
	api.HandleFunc("POST /api/v1/sessions/{id}/prompt", s.handlePrompt)
	api.HandleFunc("POST /api/v1/sessions/{id}/cancel", s.handleCancel)
	api.HandleFunc("POST /api/v1/sessions/{id}/permission", s.handlePermission)
	api.HandleFunc("GET /api/v1/sessions/{id}/events", s.handleListEvents)

	// Full-text search.
	api.HandleFunc("GET /api/v1/search", s.handleSearch)

	// Workspaces & git diff.
	api.HandleFunc("GET /api/v1/workspaces", s.handleListWorkspaces)
	api.HandleFunc("POST /api/v1/workspaces", s.handleCreateWorkspace)
	api.HandleFunc("POST /api/v1/workspaces/pull", s.handlePullWorkspace)
	api.HandleFunc("DELETE /api/v1/workspaces", s.handleDeleteWorkspace)
	api.HandleFunc("GET /api/v1/workspaces/files", s.handleSearchFiles)
	api.HandleFunc("GET /api/v1/workspaces/diff", s.handleGitDiff)
	api.HandleFunc("GET /api/v1/workspaces/branches", s.handleListBranches)

	// GitHub & Git auth/repo integration.
	api.HandleFunc("GET /api/v1/git/status", s.handleGitStatus)
	api.HandleFunc("POST /api/v1/git/login", s.handleGitLogin)
	api.HandleFunc("POST /api/v1/git/login/device", s.handleGitDeviceLoginStart)
	api.HandleFunc("GET /api/v1/git/login/device", s.handleGitDeviceLoginStatus)
	api.HandleFunc("POST /api/v1/git/logout", s.handleGitLogout)
	api.HandleFunc("GET /api/v1/git/repos", s.handleListGHRepos)
	api.HandleFunc("POST /api/v1/git/repos", s.handleCreateGHRepo)
	api.HandleFunc("POST /api/v1/git/clone", s.handleCloneGHRepo)

	// Quota usage.
	api.HandleFunc("GET /api/v1/usage", s.handleUsage)

	// Push notifications.
	api.HandleFunc("GET /api/v1/push/vapid-key", s.handleVAPIDKey)
	api.HandleFunc("POST /api/v1/push/subscribe", s.handlePushSubscribe)
	api.HandleFunc("DELETE /api/v1/push/subscribe", s.handlePushUnsubscribe)
	api.HandleFunc("POST /api/v1/push/test", s.handlePushTest)

	// Global dev-toolchain management (mise).
	api.HandleFunc("GET /api/v1/tools", s.handleToolsList)
	api.HandleFunc("GET /api/v1/tools/outdated", s.handleToolsOutdated)
	api.HandleFunc("GET /api/v1/tools/registry", s.handleToolsRegistry)
	api.HandleFunc("GET /api/v1/tools/versions", s.handleToolsVersions)
	api.HandleFunc("POST /api/v1/tools/install", s.handleToolsInstall)
	api.HandleFunc("POST /api/v1/tools/remove", s.handleToolsRemove)
	api.HandleFunc("POST /api/v1/tools/upgrade", s.handleToolsUpgrade)
	api.HandleFunc("POST /api/v1/tools/prune", s.handleToolsPrune)

	// Multiplexed WebSocket.
	api.HandleFunc("GET /api/v1/ws", s.handleWS)

	mux.Handle("/api/", s.auth.Middleware(api))
	mux.Handle("/", s.staticHandler())
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	dbErr := s.store.Ping(ctx)
	acpUp := s.acp != nil && s.acp.IsRunning()
	status := http.StatusOK
	if dbErr != nil {
		status = http.StatusServiceUnavailable
	}
	resp := map[string]any{
		"ok":    dbErr == nil,
		"db":    dbErr == nil,
		"acp":   acpUp,
		"mode":  s.cfg.TailscaleMode,
		"tools": s.tools != nil && s.tools.Available(),
	}
	if dbErr != nil {
		resp["dbError"] = dbErr.Error()
	}
	writeJSON(w, status, resp)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context())
	var agentInfo *acp.InitializeResult
	if s.acp != nil {
		agentInfo = s.acp.AgentInfo()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":            u,
		"mode":            s.cfg.TailscaleMode,
		"passwordEnabled": s.cfg.AppPassword != "",
		"agySignedIn":     s.cli.AuthStatus(r.Context()),
		"acpRunning":      s.acp != nil && s.acp.IsRunning(),
		"agentInfo":       agentInfo,
		"toolsAvailable":  s.tools != nil && s.tools.Available(),
		"pushConfigured":  s.push != nil && s.push.SubjectConfigured(),
	})
}

func (s *Server) handleAgyAuthStatus(w http.ResponseWriter, r *http.Request) {
	signedIn := s.cli.AuthStatus(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"signedIn": signedIn,
		"login":    s.cli.GetLoginState(),
	})
}

func (s *Server) handleAgyAuthStart(w http.ResponseWriter, r *http.Request) {
	st, err := s.cli.StartHeadlessLogin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "login": st})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleAgyAuthCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	st, err := s.cli.SubmitLoginCode(r.Context(), req.Code)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "login": st})
		return
	}
	signedIn := s.cli.AuthStatus(r.Context())
	if signedIn {
		go func() {
			if s.acp != nil && !s.acp.IsRunning() {
				sctx, scancel := context.WithTimeout(context.Background(), 20*time.Second)
				_ = s.acp.Start(sctx)
				scancel()
			}
			syncCtx, syncCancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = s.hub.SyncSessions(syncCtx)
			syncCancel()
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"signedIn": signedIn,
		"login":    st,
	})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("sync") == "true" {
		_ = s.hub.SyncSessions(r.Context())
	}
	includeArchived := r.URL.Query().Get("includeArchived") == "true"
	list, err := s.store.ListSessions(r.Context(), includeArchived)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":           list,
		"pendingPermissions": s.hub.PendingPermissions(""),
	})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cwd         string `json:"cwd"`
		Title       string `json:"title"`
		Branch      string `json:"branch"`
		NewBranch   string `json:"newBranch"`
		Pull        bool   `json:"pull"`
		UseWorktree bool   `json:"useWorktree"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	cwd, err := s.ws.Resolve(req.Cwd)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Branch != "" || req.NewBranch != "" || req.Pull || req.UseWorktree {
		info, perr := s.ws.PrepareWorkspace(r.Context(), workspace.PrepareOptions{
			Cwd:         cwd,
			Branch:      req.Branch,
			NewBranch:   req.NewBranch,
			Pull:        req.Pull,
			UseWorktree: req.UseWorktree,
		})
		if perr != nil {
			writeErr(w, http.StatusBadRequest, perr)
			return
		}
		cwd = info.Path
	}
	ses, err := s.hub.CreateSession(r.Context(), cwd, strings.TrimSpace(req.Title))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, ses)
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ses, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":            ses,
		"pendingPermissions": s.hub.PendingPermissions(id),
	})
}

func (s *Server) handlePatchSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var patch store.SessionPatch
	if !decodeJSON(w, r, maxJSONBody, &patch) {
		return
	}
	ses, err := s.store.UpdateSessionMeta(r.Context(), id, patch)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.hub.BroadcastGlobal(session.WSMessage{
		Type:      "session_updated",
		SessionID: ses.ID,
		Session:   &ses,
	})
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.hub.DeleteSession(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleForkSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ses, err := s.hub.ForkSession(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, ses)
}

func (s *Server) handleSetConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if req.ConfigID == "" || req.Value == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "configId and value are required"})
		return
	}
	ses, err := s.hub.SetConfigOption(r.Context(), id, req.ConfigID, req.Value)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Parts []acp.PromptPart `json:"parts"`
		Text  string           `json:"text"`
	}
	if !decodeJSON(w, r, maxPromptBody, &req) {
		return
	}
	parts := req.Parts
	if len(parts) == 0 && strings.TrimSpace(req.Text) != "" {
		parts = []acp.PromptPart{{Type: "text", Text: req.Text}}
	}
	if len(parts) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "prompt cannot be empty"})
		return
	}
	if err := s.hub.SendPrompt(r.Context(), id, parts); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.hub.CancelSession(r.Context(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePermission(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		RequestID string `json:"requestId"`
		OptionID  string `json:"optionId"`
		Cancelled bool   `json:"cancelled"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if err := s.hub.RespondPermission(r.Context(), id, req.RequestID, req.OptionID, req.Cancelled); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	afterSeq, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.store.ListEventsAfter(r.Context(), id, afterSeq, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events":             events,
		"pendingPermissions": s.hub.PendingPermissions(id),
	})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	results, err := s.store.SearchSessions(r.Context(), q, 25)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleListWorkspaces(w http.ResponseWriter, r *http.Request) {
	items, err := s.ws.List(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"root":       s.ws.Root(),
		"workspaces": items,
	})
}

func (s *Server) handleCreateWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		GitURL string `json:"gitUrl"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	info, err := s.ws.CreateOrClone(r.Context(), req.Name, req.GitURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleSearchFiles(w http.ResponseWriter, r *http.Request) {
	cwd := r.URL.Query().Get("cwd")
	q := r.URL.Query().Get("q")
	files, err := s.ws.SearchFiles(r.Context(), cwd, q, 30)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handleGitDiff(w http.ResponseWriter, r *http.Request) {
	cwd := r.URL.Query().Get("cwd")
	diff, err := s.ws.GitDiff(r.Context(), cwd)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

func (s *Server) handleListBranches(w http.ResponseWriter, r *http.Request) {
	cwd := r.URL.Query().Get("cwd")
	res, err := s.ws.ListBranches(r.Context(), cwd)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGitStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.ws.GitStatus(r.Context()))
}

func (s *Server) handleGitLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		GitName  string `json:"gitName"`
		GitEmail string `json:"gitEmail"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	st, err := s.ws.GHLoginWithToken(r.Context(), req.Token, req.GitName, req.GitEmail)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleGitLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.ws.GHLogout(r.Context()); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListGHRepos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	refresh := r.URL.Query().Get("refresh") == "true"
	repos, err := s.ws.ListGHRepos(r.Context(), q, refresh)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func (s *Server) handleCloneGHRepo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Repo string `json:"repo"`
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	info, err := s.ws.CloneGHRepo(r.Context(), req.Repo, req.Name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleGitDeviceLoginStart(w http.ResponseWriter, r *http.Request) {
	state, err := s.ws.StartGHDeviceLogin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "state": state})
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleGitDeviceLoginStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"state":  s.ws.GetGHDeviceLoginState(),
		"status": s.ws.GitStatus(r.Context()),
	})
}

func (s *Server) handleCreateGHRepo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Private     bool   `json:"private"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	info, err := s.ws.CreateGHRepo(r.Context(), req.Name, req.Description, req.Private)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handlePullWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cwd string `json:"cwd"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	info, err := s.ws.PullWorkspace(r.Context(), req.Cwd)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDeleteWorkspace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cwd string `json:"cwd"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if err := s.ws.DeleteLocalWorkspace(r.Context(), req.Cwd); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "true"
	raw, err := s.cli.Usage(r.Context(), force)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleVAPIDKey(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"publicKey":      s.push.PublicKey(),
		"pushConfigured": s.push.SubjectConfigured(),
	})
}

func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256DH string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if req.Endpoint == "" || req.Keys.P256DH == "" || req.Keys.Auth == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid push subscription"})
		return
	}
	if err := s.store.SavePushSub(r.Context(), store.PushSubscription{
		Endpoint:  req.Endpoint,
		P256DH:    req.Keys.P256DH,
		Auth:      req.Keys.Auth,
		UserAgent: r.UserAgent(),
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if req.Endpoint != "" {
		_ = s.store.DeletePushSub(r.Context(), req.Endpoint)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePushTest(w http.ResponseWriter, r *http.Request) {
	s.push.Send(r.Context(), push.Notification{
		Title: "AGY Remote",
		Body:  "Push notifications are working!",
		Tag:   "test-notification",
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleToolsList(w http.ResponseWriter, r *http.Request) {
	avail := s.tools != nil && s.tools.Available()
	if !avail {
		writeJSON(w, http.StatusOK, map[string]any{
			"available": false,
			"tools":     []tools.InstalledTool{},
			"jobs":      []tools.Job{},
		})
		return
	}
	installed, err := s.tools.List(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"available": true,
			"tools":     []tools.InstalledTool{},
			"jobs":      s.tools.ListJobs(),
			"error":     err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available": true,
		"tools":     installed,
		"jobs":      s.tools.ListJobs(),
	})
}

func (s *Server) handleToolsOutdated(w http.ResponseWriter, r *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	bump := r.URL.Query().Get("bump") != "false"
	items, err := s.tools.CheckOutdated(r.Context(), bump)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"outdated": items})
}

func (s *Server) handleToolsRegistry(w http.ResponseWriter, r *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	q := r.URL.Query().Get("q")
	items, err := s.tools.SearchRegistry(r.Context(), q, 30)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": items})
}

func (s *Server) handleToolsVersions(w http.ResponseWriter, r *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	tool := r.URL.Query().Get("tool")
	items, err := s.tools.ListRemoteVersions(r.Context(), tool, 30)
	if errors.Is(err, tools.ErrInvalidArg) {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": items})
}

func (s *Server) handleToolsInstall(w http.ResponseWriter, r *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	var req struct {
		Tool    string `json:"tool"`
		Version string `json:"version"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	job, err := s.tools.StartInstall(req.Tool, req.Version)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleToolsRemove(w http.ResponseWriter, r *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	var req struct {
		Tool string `json:"tool"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	job, err := s.tools.StartRemove(req.Tool)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleToolsUpgrade(w http.ResponseWriter, r *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	var req struct {
		Tool string `json:"tool"`
		Bump bool   `json:"bump"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	job, err := s.tools.StartUpgrade(req.Tool, req.Bump)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleToolsPrune(w http.ResponseWriter, _ *http.Request) {
	if s.tools == nil || !s.tools.Available() {
		writeErr(w, http.StatusServiceUnavailable, tools.ErrNotAvail)
		return
	}
	job := s.tools.StartPrune()
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		s.logger.Debug("ws accept failed", "err", err)
		return
	}
	defer func() { _ = conn.CloseNow() }()

	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	sub := s.hub.AddSubscriber(hex.EncodeToString(idBytes))
	defer s.hub.RemoveSubscriber(sub.ID)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Writer goroutine.
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-sub.Ch:
				if !ok {
					return
				}
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := wsjson.Write(wctx, conn, msg)
				wcancel()
				if err != nil {
					return
				}
			}
		}
	}()

	// Reader loop.
	for {
		var cmd struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
			AfterSeq  int64  `json:"afterSeq"`
			Visible   bool   `json:"visible"`
		}
		if err := wsjson.Read(ctx, conn, &cmd); err != nil {
			return
		}
		switch cmd.Type {
		case "subscribe_session":
			sub.SetSession(cmd.SessionID)
			if cmd.SessionID != "" {
				events, err := s.store.ListEventsAfter(ctx, cmd.SessionID, cmd.AfterSeq, 1000)
				if err == nil {
					select {
					case sub.Ch <- session.WSMessage{
						Type:               "catchup",
						SessionID:          cmd.SessionID,
						Events:             events,
						PendingPermissions: s.hub.PendingPermissions(cmd.SessionID),
					}:
					default:
					}
				}
				go s.hub.MarkRead(context.Background(), cmd.SessionID)
			}
		case "unsubscribe_session":
			sub.SetSession("")
		case "visibility":
			sub.SetVisible(cmd.Visible)
			if cmd.Visible {
				sid, _ := sub.View()
				if sid != "" {
					go s.hub.MarkRead(context.Background(), sid)
				}
			}
		case "ping":
			select {
			case sub.Ch <- session.WSMessage{Type: "pong"}:
			default:
			}
		}
	}
}

func (s *Server) staticHandler() http.Handler {
	fileServer := http.FileServer(http.FS(s.staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if p == "/" {
			p = "/index.html"
		}
		rel := strings.TrimPrefix(p, "/")
		if _, err := fs.Stat(s.staticFS, rel); err != nil {
			// SPA fallback to index.html
			r.URL.Path = "/"
			w.Header().Set("Cache-Control", "no-cache")
			fileServer.ServeHTTP(w, r)
			return
		}
		switch {
		case strings.HasPrefix(p, "/assets/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case p == "/index.html" || p == "/sw.js" || p == "/manifest.webmanifest":
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json: " + err.Error()})
		return false
	}
	return true
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
