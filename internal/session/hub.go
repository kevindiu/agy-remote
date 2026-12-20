package session

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kevindiu/agy-remote/internal/acp"
	"github.com/kevindiu/agy-remote/internal/push"
	"github.com/kevindiu/agy-remote/internal/store"
)

const coalesceWindow = 80 * time.Millisecond

// Store defines the persistence methods required by Hub (allows fast unit tests).
type Store interface {
	UpsertSession(ctx context.Context, ses store.Session) (store.Session, error)
	GetSession(ctx context.Context, id string) (store.Session, error)
	ListSessions(ctx context.Context, includeArchived bool) ([]store.Session, error)
	UpdateSessionMeta(ctx context.Context, id string, patch store.SessionPatch) (store.Session, error)
	SetSessionStatus(ctx context.Context, id, status string) (store.Session, error)
	SetSessionPreview(ctx context.Context, id, preview string) (store.Session, error)
	SetSessionTitle(ctx context.Context, id, title string) (store.Session, error)
	SetSessionConfig(ctx context.Context, id, modelID, thoughtLevel, mode string, configOptions json.RawMessage) (store.Session, error)
	SetSessionCommands(ctx context.Context, id string, commands json.RawMessage) (store.Session, error)
	SetSessionUsage(ctx context.Context, id string, used, size int64) (store.Session, error)
	IncrementUnread(ctx context.Context, id string) (store.Session, error)
	ResetUnread(ctx context.Context, id string) (store.Session, error)
	DeleteSession(ctx context.Context, id string) error
	AppendEvent(ctx context.Context, sessionID, eventType string, payload json.RawMessage) (store.SessionEvent, error)
	ListEventsAfter(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]store.SessionEvent, error)
	SearchSessions(ctx context.Context, query string, limit int) ([]store.SearchResult, error)
}

// PushSender dispatches notifications (satisfied by *push.Notifier).
type PushSender interface {
	Send(ctx context.Context, notif push.Notification)
}

// WSMessage is a JSON envelope pushed over WebSocket to connected clients.
type WSMessage struct {
	Type               string                  `json:"type"`
	SessionID          string                  `json:"sessionId,omitempty"`
	Seq                int64                   `json:"seq,omitempty"`
	EventType          string                  `json:"eventType,omitempty"`
	Payload            json.RawMessage         `json:"payload,omitempty"`
	Events             []store.SessionEvent    `json:"events,omitempty"`
	Session            *store.Session          `json:"session,omitempty"`
	Permission         *acp.PendingPermission  `json:"permission,omitempty"`
	PendingPermissions []acp.PendingPermission `json:"pendingPermissions,omitempty"`
	RequestID          string                  `json:"requestId,omitempty"`
	Job                any                     `json:"job,omitempty"`
	CreatedAt          *time.Time              `json:"createdAt,omitempty"`
}

// Subscriber represents one connected WebSocket client.
type Subscriber struct {
	ID         string
	Ch         chan WSMessage
	SessionID  string
	Visible    bool
	mu         sync.RWMutex
}

func (s *Subscriber) SetView(sessionID string, visible bool) {
	s.mu.Lock()
	s.SessionID = sessionID
	s.Visible = visible
	s.mu.Unlock()
}

func (s *Subscriber) SetSession(sessionID string) {
	s.mu.Lock()
	s.SessionID = sessionID
	s.mu.Unlock()
}

func (s *Subscriber) SetVisible(visible bool) {
	s.mu.Lock()
	s.Visible = visible
	s.mu.Unlock()
}

func (s *Subscriber) View() (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.SessionID, s.Visible
}

type chunkBuffer struct {
	eventType string // "thought" | "assistant"
	messageID string
	text      strings.Builder
	timer     *time.Timer
}

// Hub orchestrates ACP sessions, event persistence/coalescing, WebSocket fanout, and push alerts.
type Hub struct {
	acp    *acp.Client
	store  Store
	push   PushSender
	logger *slog.Logger

	mu           sync.Mutex
	loaded       map[string]bool
	activeTurns  map[string]bool
	permissions  map[string]acp.PendingPermission // key: sessionID + ":" + requestID
	buffers      map[string]*chunkBuffer
	subs         map[string]*Subscriber
	shuttingDown atomic.Bool
}

// MarkShuttingDown marks the hub as restarting so interrupted ACP turns show a friendly notice.
func (h *Hub) MarkShuttingDown() {
	h.shuttingDown.Store(true)
}

func NewHub(client *acp.Client, st Store, notifier PushSender, logger *slog.Logger) *Hub {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Hub{
		acp:         client,
		store:       st,
		push:        notifier,
		logger:      logger,
		loaded:      make(map[string]bool),
		activeTurns: make(map[string]bool),
		permissions: make(map[string]acp.PendingPermission),
		buffers:     make(map[string]*chunkBuffer),
		subs:        make(map[string]*Subscriber),
	}
	if client != nil {
		client.OnSessionUpdate = h.HandleSessionUpdate
		client.OnPermissionRequest = h.HandlePermissionRequest
		client.OnStateChange = func(running bool, _ *acp.InitializeResult) {
			if !running {
				h.mu.Lock()
				h.loaded = make(map[string]bool)
				h.mu.Unlock()
			}
		}
	}
	return h
}

func (h *Hub) AddSubscriber(id string) *Subscriber {
	sub := &Subscriber{
		ID:      id,
		Ch:      make(chan WSMessage, 128),
		Visible: true,
	}
	h.mu.Lock()
	h.subs[id] = sub
	h.mu.Unlock()
	return sub
}

func (h *Hub) RemoveSubscriber(id string) {
	h.mu.Lock()
	sub, ok := h.subs[id]
	if ok {
		delete(h.subs, id)
	}
	h.mu.Unlock()
	if ok {
		close(sub.Ch)
	}
}

func (h *Hub) BroadcastGlobal(msg WSMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, sub := range h.subs {
		select {
		case sub.Ch <- msg:
		default:
			// Slow consumer; client will catch up via after_seq on reconnect.
		}
	}
}

func (h *Hub) broadcastSessionEvent(sessionID string, ev store.SessionEvent) {
	t := ev.CreatedAt
	h.BroadcastGlobal(WSMessage{
		Type:      "event",
		SessionID: sessionID,
		Seq:       ev.Seq,
		EventType: ev.EventType,
		Payload:   ev.Payload,
		CreatedAt: &t,
	})
}

func (h *Hub) broadcastSessionUpdated(ses store.Session) {
	cp := ses
	h.BroadcastGlobal(WSMessage{
		Type:      "session_updated",
		SessionID: ses.ID,
		Session:   &cp,
	})
}

func (h *Hub) HasForegroundViewer(sessionID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, sub := range h.subs {
		sid, vis := sub.View()
		if vis && sid == sessionID {
			return true
		}
	}
	return false
}

func (h *Hub) PendingPermissions(sessionID string) []acp.PendingPermission {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []acp.PendingPermission
	for _, p := range h.permissions {
		if sessionID == "" || p.SessionID == sessionID {
			out = append(out, p)
		}
	}
	if out == nil {
		out = []acp.PendingPermission{}
	}
	return out
}

// SyncSessions merges sessions reported by `agy acp` session/list into Postgres.
func (h *Hub) SyncSessions(ctx context.Context) error {
	if h.acp == nil || !h.acp.IsRunning() {
		return nil
	}
	summaries, err := h.acp.ListSessions(ctx)
	if err != nil {
		return err
	}
	for _, s := range summaries {
		updatedAt := time.Now().UTC()
		if t, err := time.Parse(time.RFC3339, s.UpdatedAt); err == nil {
			updatedAt = t
		}
		_, _ = h.store.UpsertSession(ctx, store.Session{
			ID:        s.SessionID,
			Title:     s.Title,
			Cwd:       s.Cwd,
			Status:    "idle",
			Mode:      "default",
			UpdatedAt: updatedAt,
		})
	}
	return nil
}

func extractConfigValues(opts []acp.ConfigOption) (modelID, thoughtLevel, mode string, raw json.RawMessage) {
	for _, o := range opts {
		switch o.ID {
		case "model":
			modelID = o.CurrentValue
		case "thought_level":
			thoughtLevel = o.CurrentValue
		case "mode":
			mode = o.CurrentValue
		}
	}
	b, _ := json.Marshal(opts)
	if len(b) == 0 {
		b = []byte("[]")
	}
	return modelID, thoughtLevel, mode, b
}

func (h *Hub) CreateSession(ctx context.Context, cwd, title string) (store.Session, error) {
	res, err := h.acp.NewSession(ctx, cwd)
	if err != nil {
		return store.Session{}, err
	}
	modelID, thoughtLevel, mode, cfgRaw := extractConfigValues(res.ConfigOptions)
	ses, err := h.store.UpsertSession(ctx, store.Session{
		ID:            res.SessionID,
		Title:         title,
		Cwd:           cwd,
		Status:        "idle",
		ModelID:       modelID,
		ThoughtLevel:  thoughtLevel,
		Mode:          mode,
		ConfigOptions: cfgRaw,
		UpdatedAt:     time.Now().UTC(),
	})
	if err != nil {
		return store.Session{}, err
	}
	h.mu.Lock()
	h.loaded[ses.ID] = true
	h.mu.Unlock()
	h.broadcastSessionUpdated(ses)
	return ses, nil
}

func (h *Hub) EnsureLoaded(ctx context.Context, sessionID string) (store.Session, error) {
	ses, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return store.Session{}, err
	}
	h.mu.Lock()
	isLoaded := h.loaded[sessionID]
	h.mu.Unlock()
	if isLoaded {
		return ses, nil
	}
	if h.acp == nil || !h.acp.IsRunning() {
		return ses, acp.ErrUnavailable
	}
	res, err := h.acp.ResumeSession(ctx, sessionID, ses.Cwd)
	if err != nil {
		return ses, err
	}
	if len(res.ConfigOptions) > 0 {
		modelID, thoughtLevel, mode, cfgRaw := extractConfigValues(res.ConfigOptions)
		if updated, uerr := h.store.SetSessionConfig(ctx, sessionID, modelID, thoughtLevel, mode, cfgRaw); uerr == nil {
			ses = updated
		}
	}
	h.mu.Lock()
	h.loaded[sessionID] = true
	h.mu.Unlock()
	h.broadcastSessionUpdated(ses)
	return ses, nil
}

func (h *Hub) ForkSession(ctx context.Context, sessionID string) (store.Session, error) {
	orig, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return store.Session{}, err
	}
	res, err := h.acp.ForkSession(ctx, sessionID, orig.Cwd)
	if err != nil {
		return store.Session{}, err
	}
	modelID, thoughtLevel, mode, cfgRaw := extractConfigValues(res.ConfigOptions)
	title := orig.Title
	if title != "" {
		title += " (Fork)"
	}
	ses, err := h.store.UpsertSession(ctx, store.Session{
		ID:            res.SessionID,
		Title:         title,
		Cwd:           orig.Cwd,
		Status:        "idle",
		ModelID:       modelID,
		ThoughtLevel:  thoughtLevel,
		Mode:          mode,
		ConfigOptions: cfgRaw,
		UpdatedAt:     time.Now().UTC(),
	})
	if err != nil {
		return store.Session{}, err
	}
	h.mu.Lock()
	h.loaded[ses.ID] = true
	h.mu.Unlock()
	h.broadcastSessionUpdated(ses)
	return ses, nil
}

func (h *Hub) SetConfigOption(ctx context.Context, sessionID, configID, value string) (store.Session, error) {
	if _, err := h.EnsureLoaded(ctx, sessionID); err != nil {
		return store.Session{}, err
	}
	opts, err := h.acp.SetConfigOption(ctx, sessionID, configID, value)
	if err != nil {
		return store.Session{}, err
	}
	modelID, thoughtLevel, mode, cfgRaw := extractConfigValues(opts)
	ses, err := h.store.SetSessionConfig(ctx, sessionID, modelID, thoughtLevel, mode, cfgRaw)
	if err != nil {
		return store.Session{}, err
	}
	h.broadcastSessionUpdated(ses)
	return ses, nil
}

func (h *Hub) MarkRead(ctx context.Context, sessionID string) {
	if ses, err := h.store.ResetUnread(ctx, sessionID); err == nil {
		h.broadcastSessionUpdated(ses)
	}
}

func (h *Hub) SendPrompt(ctx context.Context, sessionID string, parts []acp.PromptPart) error {
	if _, err := h.EnsureLoaded(ctx, sessionID); err != nil {
		return err
	}
	h.mu.Lock()
	if h.activeTurns[sessionID] {
		h.mu.Unlock()
		return errors.New("session is already running")
	}
	h.activeTurns[sessionID] = true
	h.mu.Unlock()

	userPayload, _ := json.Marshal(map[string]any{"parts": parts})
	if ev, err := h.store.AppendEvent(ctx, sessionID, "user", userPayload); err == nil {
		h.broadcastSessionEvent(sessionID, ev)
	}
	if ses, err := h.store.SetSessionStatus(ctx, sessionID, "running"); err == nil {
		h.broadcastSessionUpdated(ses)
	}

	// Execute ACP turn asynchronously so HTTP returns immediately while streaming via WebSocket.
	go h.runPromptTurn(sessionID, parts)
	return nil
}

func (h *Hub) runPromptTurn(sessionID string, parts []acp.PromptPart) {
	ctx := context.Background()
	res, err := h.acp.Prompt(ctx, sessionID, parts)
	// Always flush any buffered chunks before finalizing the turn.
	h.flushBuffer(sessionID)

	h.mu.Lock()
	delete(h.activeTurns, sessionID)
	h.mu.Unlock()

	if err != nil {
		if h.shuttingDown.Load() {
			noticePayload, _ := json.Marshal(map[string]any{"text": "Server restarted — send a message to continue"})
			if ev, aerr := h.store.AppendEvent(ctx, sessionID, "error", noticePayload); aerr == nil {
				h.broadcastSessionEvent(sessionID, ev)
			}
			if ses, serr := h.store.SetSessionStatus(ctx, sessionID, "idle"); serr == nil {
				h.broadcastSessionUpdated(ses)
			}
			return
		}
		errPayload, _ := json.Marshal(map[string]any{"text": err.Error()})
		if ev, aerr := h.store.AppendEvent(ctx, sessionID, "error", errPayload); aerr == nil {
			h.broadcastSessionEvent(sessionID, ev)
		}
		if ses, serr := h.store.SetSessionStatus(ctx, sessionID, "error"); serr == nil {
			h.broadcastSessionUpdated(ses)
		}
		if h.push != nil && !h.HasForegroundViewer(sessionID) {
			title := h.sessionTitle(ctx, sessionID)
			h.push.Send(ctx, push.Notification{
				Title:     "Error: " + title,
				Body:      truncate(err.Error(), 140),
				Tag:       "session-" + sessionID,
				SessionID: sessionID,
				Urgent:    true,
			})
		}
		return
	}

	donePayload, _ := json.Marshal(map[string]any{
		"stopReason": res.StopReason,
		"usage":      res.Usage,
	})
	if ev, aerr := h.store.AppendEvent(ctx, sessionID, "turn_complete", donePayload); aerr == nil {
		h.broadcastSessionEvent(sessionID, ev)
	}

	ses, serr := h.store.SetSessionStatus(ctx, sessionID, "idle")
	if serr == nil && !h.HasForegroundViewer(sessionID) {
		if u, uerr := h.store.IncrementUnread(ctx, sessionID); uerr == nil {
			ses = u
		}
		if h.push != nil {
			preview := ses.LastMessagePreview
			if preview == "" {
				preview = "Turn completed"
			}
			title := ses.Title
			if title == "" {
				title = "Antigravity"
			}
			h.push.Send(ctx, push.Notification{
				Title:     title,
				Body:      truncate(preview, 140),
				Tag:       "session-" + sessionID,
				SessionID: sessionID,
			})
		}
	}
	if serr == nil {
		h.broadcastSessionUpdated(ses)
	}
}

func (h *Hub) CancelSession(ctx context.Context, sessionID string) error {
	if h.acp == nil || !h.acp.IsRunning() {
		return acp.ErrUnavailable
	}
	return h.acp.Cancel(sessionID)
}

func (h *Hub) RespondPermission(ctx context.Context, sessionID, requestID, optionID string, cancelled bool) error {
	key := sessionID + ":" + requestID
	h.mu.Lock()
	req, ok := h.permissions[key]
	if ok {
		delete(h.permissions, key)
	}
	stillWaiting := false
	for _, p := range h.permissions {
		if p.SessionID == sessionID {
			stillWaiting = true
			break
		}
	}
	running := h.activeTurns[sessionID]
	h.mu.Unlock()
	if !ok {
		return store.ErrNotFound
	}

	if err := h.acp.RespondPermission(req.RawID, optionID, cancelled); err != nil {
		return err
	}

	payload, _ := json.Marshal(map[string]any{
		"requestId": requestID,
		"optionId":  optionID,
		"cancelled": cancelled,
	})
	if ev, err := h.store.AppendEvent(ctx, sessionID, "permission_resolved", payload); err == nil {
		h.broadcastSessionEvent(sessionID, ev)
	}
	h.BroadcastGlobal(WSMessage{
		Type:      "permission_resolved",
		SessionID: sessionID,
		RequestID: requestID,
	})
	if !stillWaiting {
		status := "idle"
		if running {
			status = "running"
		}
		if ses, err := h.store.SetSessionStatus(ctx, sessionID, status); err == nil {
			h.broadcastSessionUpdated(ses)
		}
	}
	return nil
}

func (h *Hub) DeleteSession(ctx context.Context, sessionID string) error {
	h.flushBuffer(sessionID)
	if h.acp != nil && h.acp.IsRunning() {
		_ = h.acp.CloseSession(ctx, sessionID)
	}
	h.mu.Lock()
	delete(h.loaded, sessionID)
	delete(h.activeTurns, sessionID)
	for k, p := range h.permissions {
		if p.SessionID == sessionID {
			delete(h.permissions, k)
		}
	}
	h.mu.Unlock()
	return h.store.DeleteSession(ctx, sessionID)
}

func (h *Hub) HandlePermissionRequest(req acp.PendingPermission) {
	h.flushBuffer(req.SessionID)
	ctx := context.Background()
	key := req.SessionID + ":" + req.RequestID
	h.mu.Lock()
	h.permissions[key] = req
	h.mu.Unlock()

	payload, _ := json.Marshal(req)
	if ev, err := h.store.AppendEvent(ctx, req.SessionID, "permission_request", payload); err == nil {
		h.broadcastSessionEvent(req.SessionID, ev)
	}
	if ses, err := h.store.SetSessionStatus(ctx, req.SessionID, "waiting_permission"); err == nil {
		h.broadcastSessionUpdated(ses)
	}
	cp := req
	h.BroadcastGlobal(WSMessage{
		Type:       "permission_request",
		SessionID:  req.SessionID,
		Permission: &cp,
	})

	if h.push != nil && !h.HasForegroundViewer(req.SessionID) {
		var tc struct {
			Title string `json:"title"`
			Name  string `json:"name"`
		}
		_ = json.Unmarshal(req.ToolCall, &tc)
		detail := tc.Title
		if detail == "" {
			detail = tc.Name
		}
		if detail == "" {
			detail = "Tool approval required"
		}
		h.push.Send(ctx, push.Notification{
			Title:     "Approval needed · " + h.sessionTitle(ctx, req.SessionID),
			Body:      truncate(detail, 140),
			Tag:       "perm-" + req.SessionID,
			SessionID: req.SessionID,
			Urgent:    true,
		})
	}
}

func (h *Hub) HandleSessionUpdate(sessionID string, raw json.RawMessage) {
	var envelope struct {
		SessionUpdate     string          `json:"sessionUpdate"`
		Title             string          `json:"title"`
		Used              int64           `json:"used"`
		Size              int64           `json:"size"`
		MessageID         string          `json:"messageId"`
		AvailableCommands json.RawMessage `json:"availableCommands"`
		Content           struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		h.logger.Warn("bad session update payload", "err", err)
		return
	}

	ctx := context.Background()
	switch envelope.SessionUpdate {
	case "agent_thought_chunk":
		h.bufferChunk(sessionID, "thought", envelope.MessageID, envelope.Content.Text)
	case "agent_message_chunk":
		h.bufferChunk(sessionID, "assistant", envelope.MessageID, envelope.Content.Text)
	case "tool_call", "tool_call_update":
		h.flushBuffer(sessionID)
		if ev, err := h.store.AppendEvent(ctx, sessionID, "tool_call", raw); err == nil {
			h.broadcastSessionEvent(sessionID, ev)
		}
	case "session_info_update":
		if strings.TrimSpace(envelope.Title) != "" {
			if ses, err := h.store.SetSessionTitle(ctx, sessionID, strings.TrimSpace(envelope.Title)); err == nil {
				h.broadcastSessionUpdated(ses)
			}
		}
	case "available_commands_update":
		if len(envelope.AvailableCommands) > 0 {
			if ses, err := h.store.SetSessionCommands(ctx, sessionID, envelope.AvailableCommands); err == nil {
				h.broadcastSessionUpdated(ses)
			}
		}
	case "usage_update":
		if ses, err := h.store.SetSessionUsage(ctx, sessionID, envelope.Used, envelope.Size); err == nil {
			h.broadcastSessionUpdated(ses)
		}
	default:
		// Ignore unknown metadata updates cleanly.
	}
}

func (h *Hub) bufferChunk(sessionID, eventType, messageID, text string) {
	if text == "" {
		return
	}
	h.mu.Lock()
	buf := h.buffers[sessionID]
	if buf != nil && (buf.eventType != eventType || buf.messageID != messageID) {
		h.mu.Unlock()
		h.flushBuffer(sessionID)
		h.mu.Lock()
		buf = nil
	}
	if buf == nil {
		buf = &chunkBuffer{
			eventType: eventType,
			messageID: messageID,
		}
		buf.timer = time.AfterFunc(coalesceWindow, func() {
			h.flushBuffer(sessionID)
		})
		h.buffers[sessionID] = buf
	}
	buf.text.WriteString(text)
	h.mu.Unlock()
}

func (h *Hub) flushBuffer(sessionID string) {
	h.mu.Lock()
	buf := h.buffers[sessionID]
	if buf == nil {
		h.mu.Unlock()
		return
	}
	delete(h.buffers, sessionID)
	if buf.timer != nil {
		buf.timer.Stop()
	}
	text := buf.text.String()
	evType := buf.eventType
	msgID := buf.messageID
	h.mu.Unlock()

	if text == "" {
		return
	}
	ctx := context.Background()
	payload, _ := json.Marshal(map[string]any{
		"text":      text,
		"messageId": msgID,
	})
	if ev, err := h.store.AppendEvent(ctx, sessionID, evType, payload); err == nil {
		h.broadcastSessionEvent(sessionID, ev)
	}
	if evType == "assistant" {
		if ses, err := h.store.SetSessionPreview(ctx, sessionID, truncate(strings.TrimSpace(text), 180)); err == nil {
			h.broadcastSessionUpdated(ses)
		}
	}
}

func (h *Hub) sessionTitle(ctx context.Context, sessionID string) string {
	if ses, err := h.store.GetSession(ctx, sessionID); err == nil && ses.Title != "" {
		return ses.Title
	}
	return "Antigravity"
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
