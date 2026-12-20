package session

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/kevindiu/agy-remote/internal/acp"
	"github.com/kevindiu/agy-remote/internal/push"
	"github.com/kevindiu/agy-remote/internal/store"
)

type memStore struct {
	mu       sync.Mutex
	sessions map[string]store.Session
	events   map[string][]store.SessionEvent
}

func newMemStore() *memStore {
	return &memStore{
		sessions: map[string]store.Session{
			"s1": {ID: "s1", Title: "Demo", Status: "idle"},
		},
		events: map[string][]store.SessionEvent{},
	}
}

func (m *memStore) UpsertSession(_ context.Context, ses store.Session) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[ses.ID] = ses
	return ses, nil
}
func (m *memStore) GetSession(_ context.Context, id string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return s, store.ErrNotFound
	}
	return s, nil
}
func (m *memStore) ListSessions(_ context.Context, _ bool) ([]store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Session
	for _, s := range m.sessions {
		out = append(out, s)
	}
	return out, nil
}
func (m *memStore) UpdateSessionMeta(_ context.Context, id string, patch store.SessionPatch) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if patch.Title != nil {
		s.Title = *patch.Title
	}
	if patch.Pinned != nil {
		s.Pinned = *patch.Pinned
	}
	if patch.Archived != nil {
		s.Archived = *patch.Archived
	}
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) SetSessionStatus(_ context.Context, id, status string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.Status = status
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) SetSessionPreview(_ context.Context, id, preview string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.LastMessagePreview = preview
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) SetSessionTitle(_ context.Context, id, title string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.Title = title
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) SetSessionConfig(_ context.Context, id, modelID, thoughtLevel, mode string, cfg json.RawMessage) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.ModelID, s.ThoughtLevel, s.Mode, s.ConfigOptions = modelID, thoughtLevel, mode, cfg
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) SetSessionCommands(_ context.Context, id string, cmds json.RawMessage) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.AvailableCommands = cmds
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) SetSessionUsage(_ context.Context, id string, used, size int64) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.ContextUsed, s.ContextSize = used, size
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) IncrementUnread(_ context.Context, id string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.UnreadCount++
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) ResetUnread(_ context.Context, id string) (store.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	s.UnreadCount = 0
	m.sessions[id] = s
	return s, nil
}
func (m *memStore) DeleteSession(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, id)
	return nil
}
func (m *memStore) AppendEvent(_ context.Context, sessionID, eventType string, payload json.RawMessage) (store.SessionEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[sessionID]
	s.LastSeq++
	m.sessions[sessionID] = s
	ev := store.SessionEvent{
		SessionID: sessionID,
		Seq:       s.LastSeq,
		EventType: eventType,
		Payload:   payload,
		CreatedAt: time.Now().UTC(),
	}
	m.events[sessionID] = append(m.events[sessionID], ev)
	return ev, nil
}
func (m *memStore) ListEventsAfter(_ context.Context, sessionID string, afterSeq int64, _ int) ([]store.SessionEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.SessionEvent
	for _, ev := range m.events[sessionID] {
		if ev.Seq > afterSeq {
			out = append(out, ev)
		}
	}
	return out, nil
}
func (m *memStore) SearchSessions(_ context.Context, _ string, _ int) ([]store.SearchResult, error) {
	return nil, nil
}

type fakePush struct {
	mu    sync.Mutex
	items []push.Notification
}

func (f *fakePush) Send(_ context.Context, n push.Notification) {
	f.mu.Lock()
	f.items = append(f.items, n)
	f.mu.Unlock()
}

func (f *fakePush) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.items)
}

func TestCoalescingAndSmartPushSuppression(t *testing.T) {
	ms := newMemStore()
	fp := &fakePush{}
	hub := NewHub(nil, ms, fp, nil)

	// Three rapid assistant chunks should coalesce into one sequenced event.
	hub.HandleSessionUpdate("s1", json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"Hel"}}`))
	hub.HandleSessionUpdate("s1", json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"lo "}}`))
	hub.HandleSessionUpdate("s1", json.RawMessage(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"world"}}`))

	// Non-chunk event forces immediate flush in order.
	hub.HandleSessionUpdate("s1", json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"t1","title":"ls"}`))

	evs, _ := ms.ListEventsAfter(context.Background(), "s1", 0, 10)
	if len(evs) != 2 {
		t.Fatalf("expected 2 coalesced events, got %d: %+v", len(evs), evs)
	}
	if evs[0].Seq != 1 || evs[0].EventType != "assistant" {
		t.Fatalf("unexpected first event: %+v", evs[0])
	}
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(evs[0].Payload, &p)
	if p.Text != "Hello world" {
		t.Fatalf("expected coalesced text 'Hello world', got %q", p.Text)
	}
	if evs[1].Seq != 2 || evs[1].EventType != "tool_call" {
		t.Fatalf("unexpected second event: %+v", evs[1])
	}

	// Smart suppression: active visible viewer suppresses push.
	sub := hub.AddSubscriber("c1")
	sub.SetView("s1", true)
	hub.HandlePermissionRequest(acp.PendingPermission{
		RawID:     json.RawMessage(`"1"`),
		RequestID: "1",
		SessionID: "s1",
		ToolCall:  json.RawMessage(`{"title":"rm -rf tmp"}`),
	})
	if fp.count() != 0 {
		t.Fatalf("expected push suppressed for foreground viewer, got %d", fp.count())
	}

	// When client goes background, urgent push fires.
	sub.SetVisible(false)
	hub.HandlePermissionRequest(acp.PendingPermission{
		RawID:     json.RawMessage(`"2"`),
		RequestID: "2",
		SessionID: "s1",
		ToolCall:  json.RawMessage(`{"title":"echo ok"}`),
	})
	if fp.count() != 1 {
		t.Fatalf("expected 1 push when viewer hidden, got %d", fp.count())
	}
}
