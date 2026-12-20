package store

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var ErrNotFound = errors.New("not found")

// Session mirrors a persisted Antigravity ACP conversation.
type Session struct {
	ID                 string          `json:"id"`
	Title              string          `json:"title"`
	Cwd                string          `json:"cwd"`
	Status             string          `json:"status"`
	ModelID            string          `json:"modelId"`
	ThoughtLevel       string          `json:"thoughtLevel"`
	Mode               string          `json:"mode"`
	ConfigOptions      json.RawMessage `json:"configOptions"`
	AvailableCommands  json.RawMessage `json:"availableCommands"`
	ContextUsed        int64           `json:"contextUsed"`
	ContextSize        int64           `json:"contextSize"`
	Pinned             bool            `json:"pinned"`
	Archived           bool            `json:"archived"`
	UnreadCount        int             `json:"unreadCount"`
	LastSeq            int64           `json:"lastSeq"`
	LastMessagePreview string          `json:"lastMessagePreview"`
	CreatedAt          time.Time       `json:"createdAt"`
	UpdatedAt          time.Time       `json:"updatedAt"`
}

// SessionEvent is a single sequenced event stored for catch-up and history replay.
type SessionEvent struct {
	ID        int64           `json:"id"`
	SessionID string          `json:"sessionId"`
	Seq       int64           `json:"seq"`
	EventType string          `json:"eventType"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
}

// SessionPatch holds optional user-editable metadata updates.
type SessionPatch struct {
	Title    *string `json:"title,omitempty"`
	Pinned   *bool   `json:"pinned,omitempty"`
	Archived *bool   `json:"archived,omitempty"`
}

// PushSubscription represents a Web Push subscription endpoint and keys.
type PushSubscription struct {
	Endpoint  string    `json:"endpoint"`
	P256DH    string    `json:"p256dh"`
	Auth      string    `json:"auth"`
	UserAgent string    `json:"userAgent"`
	CreatedAt time.Time `json:"createdAt"`
}

// SearchResult represents a full-text search hit across sessions and events.
type SearchResult struct {
	Session Session `json:"session"`
	Snippet string  `json:"snippet"`
}

// Store provides PostgreSQL persistence for agy-remote.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to PostgreSQL and returns a ready Store.
func Open(ctx context.Context, dsn string) (*Store, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	cfg.MaxConns = 16
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Close closes the underlying pool.
func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// Migrate applies embedded SQL migrations idempotently.
func (s *Store) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}
	type migrationFile struct {
		version int
		name    string
	}
	var files []migrationFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(e.Name(), "_")
		if !ok {
			return fmt.Errorf("invalid migration filename: %s", e.Name())
		}
		ver, err := strconv.Atoi(prefix)
		if err != nil {
			return fmt.Errorf("invalid migration version %q: %w", prefix, err)
		}
		files = append(files, migrationFile{version: ver, name: e.Name()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].version < files[j].version })

	if _, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	for _, mf := range files {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, mf.version).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %d: %w", mf.version, err)
		}
		if exists {
			continue
		}
		sqlBytes, err := migrationsFS.ReadFile("migrations/" + mf.name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", mf.name, err)
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", mf.version, err)
		}
		if _, err := tx.Exec(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("exec migration %s: %w", mf.name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, mf.version); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("record migration %d: %w", mf.version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %d: %w", mf.version, err)
		}
	}
	return nil
}

const sessionColumns = `
	id, title, cwd, status, model_id, thought_level, mode,
	config_options, available_commands, context_used, context_size,
	pinned, archived, unread_count, last_seq, last_message_preview,
	created_at, updated_at
`

func scanSession(row pgx.Row) (Session, error) {
	var ses Session
	err := row.Scan(
		&ses.ID, &ses.Title, &ses.Cwd, &ses.Status, &ses.ModelID, &ses.ThoughtLevel, &ses.Mode,
		&ses.ConfigOptions, &ses.AvailableCommands, &ses.ContextUsed, &ses.ContextSize,
		&ses.Pinned, &ses.Archived, &ses.UnreadCount, &ses.LastSeq, &ses.LastMessagePreview,
		&ses.CreatedAt, &ses.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ses, ErrNotFound
	}
	if len(ses.ConfigOptions) == 0 {
		ses.ConfigOptions = json.RawMessage(`[]`)
	}
	if len(ses.AvailableCommands) == 0 {
		ses.AvailableCommands = json.RawMessage(`[]`)
	}
	return ses, err
}

func normalizeJSON(raw json.RawMessage, fallback string) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage(fallback)
	}
	return raw
}

// UpsertSession inserts or updates a session record while preserving user annotations when already present.
func (s *Store) UpsertSession(ctx context.Context, ses Session) (Session, error) {
	if ses.Status == "" {
		ses.Status = "idle"
	}
	if ses.Mode == "" {
		ses.Mode = "default"
	}
	cfg := normalizeJSON(ses.ConfigOptions, "[]")
	cmds := normalizeJSON(ses.AvailableCommands, "[]")
	if ses.UpdatedAt.IsZero() {
		ses.UpdatedAt = time.Now().UTC()
	}

	row := s.pool.QueryRow(ctx, `
		INSERT INTO sessions (
			id, title, cwd, status, model_id, thought_level, mode,
			config_options, available_commands, context_used, context_size,
			pinned, archived, unread_count, last_message_preview, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11,
			$12, $13, $14, $15, $16
		)
		ON CONFLICT (id) DO UPDATE SET
			title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE sessions.title END,
			cwd = CASE WHEN EXCLUDED.cwd <> '' THEN EXCLUDED.cwd ELSE sessions.cwd END,
			status = COALESCE(NULLIF(EXCLUDED.status, ''), sessions.status),
			model_id = CASE WHEN EXCLUDED.model_id <> '' THEN EXCLUDED.model_id ELSE sessions.model_id END,
			thought_level = CASE WHEN EXCLUDED.thought_level <> '' THEN EXCLUDED.thought_level ELSE sessions.thought_level END,
			mode = CASE WHEN EXCLUDED.mode <> '' THEN EXCLUDED.mode ELSE sessions.mode END,
			config_options = CASE WHEN jsonb_array_length(EXCLUDED.config_options) > 0 THEN EXCLUDED.config_options ELSE sessions.config_options END,
			available_commands = CASE WHEN jsonb_array_length(EXCLUDED.available_commands) > 0 THEN EXCLUDED.available_commands ELSE sessions.available_commands END,
			context_used = CASE WHEN EXCLUDED.context_used > 0 THEN EXCLUDED.context_used ELSE sessions.context_used END,
			context_size = CASE WHEN EXCLUDED.context_size > 0 THEN EXCLUDED.context_size ELSE sessions.context_size END,
			last_message_preview = CASE WHEN EXCLUDED.last_message_preview <> '' THEN EXCLUDED.last_message_preview ELSE sessions.last_message_preview END,
			updated_at = GREATEST(sessions.updated_at, EXCLUDED.updated_at)
		RETURNING `+sessionColumns,
		ses.ID, ses.Title, ses.Cwd, ses.Status, ses.ModelID, ses.ThoughtLevel, ses.Mode,
		cfg, cmds, ses.ContextUsed, ses.ContextSize,
		ses.Pinned, ses.Archived, ses.UnreadCount, ses.LastMessagePreview, ses.UpdatedAt,
	)
	return scanSession(row)
}

func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = $1`, id)
	return scanSession(row)
}

func (s *Store) ListSessions(ctx context.Context, includeArchived bool) ([]Session, error) {
	query := `SELECT ` + sessionColumns + ` FROM sessions`
	if !includeArchived {
		query += ` WHERE archived = FALSE`
	}
	query += ` ORDER BY pinned DESC, updated_at DESC`
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		ses, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ses)
	}
	if out == nil {
		out = []Session{}
	}
	return out, rows.Err()
}

func (s *Store) UpdateSessionMeta(ctx context.Context, id string, patch SessionPatch) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET
			title = COALESCE($2, title),
			pinned = COALESCE($3, pinned),
			archived = COALESCE($4, archived),
			updated_at = now()
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, patch.Title, patch.Pinned, patch.Archived,
	)
	return scanSession(row)
}

func (s *Store) SetSessionStatus(ctx context.Context, id, status string) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET status = $2, updated_at = now()
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, status,
	)
	return scanSession(row)
}

func (s *Store) SetSessionPreview(ctx context.Context, id, preview string) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET last_message_preview = $2, updated_at = now()
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, preview,
	)
	return scanSession(row)
}

func (s *Store) SetSessionTitle(ctx context.Context, id, title string) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET title = $2, updated_at = now()
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, title,
	)
	return scanSession(row)
}

func (s *Store) SetSessionConfig(ctx context.Context, id, modelID, thoughtLevel, mode string, configOptions json.RawMessage) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET
			model_id = CASE WHEN $2 <> '' THEN $2 ELSE model_id END,
			thought_level = CASE WHEN $3 <> '' THEN $3 ELSE thought_level END,
			mode = CASE WHEN $4 <> '' THEN $4 ELSE mode END,
			config_options = $5,
			updated_at = now()
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, modelID, thoughtLevel, mode, normalizeJSON(configOptions, "[]"),
	)
	return scanSession(row)
}

func (s *Store) SetSessionCommands(ctx context.Context, id string, commands json.RawMessage) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET available_commands = $2
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, normalizeJSON(commands, "[]"),
	)
	return scanSession(row)
}

func (s *Store) SetSessionUsage(ctx context.Context, id string, used, size int64) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET context_used = $2, context_size = $3
		WHERE id = $1
		RETURNING `+sessionColumns,
		id, used, size,
	)
	return scanSession(row)
}

func (s *Store) IncrementUnread(ctx context.Context, id string) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET unread_count = unread_count + 1, updated_at = now()
		WHERE id = $1
		RETURNING `+sessionColumns,
		id,
	)
	return scanSession(row)
}

func (s *Store) ResetUnread(ctx context.Context, id string) (Session, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE sessions SET unread_count = 0
		WHERE id = $1
		RETURNING `+sessionColumns,
		id,
	)
	return scanSession(row)
}

// ResetInterruptedSessions clears stale running/waiting statuses left behind by a prior restart.
func (s *Store) ResetInterruptedSessions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE sessions SET status = 'idle'
		WHERE status IN ('running', 'waiting_permission')
	`)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AppendEvent atomically allocates the next seq for sessionID and inserts the event.
func (s *Store) AppendEvent(ctx context.Context, sessionID, eventType string, payload json.RawMessage) (SessionEvent, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SessionEvent{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var seq int64
	err = tx.QueryRow(ctx, `
		UPDATE sessions
		SET last_seq = last_seq + 1, updated_at = now()
		WHERE id = $1
		RETURNING last_seq
	`, sessionID).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionEvent{}, ErrNotFound
	}
	if err != nil {
		return SessionEvent{}, err
	}

	norm := normalizeJSON(payload, "{}")
	var ev SessionEvent
	err = tx.QueryRow(ctx, `
		INSERT INTO session_events (session_id, seq, event_type, payload)
		VALUES ($1, $2, $3, $4)
		RETURNING id, session_id, seq, event_type, payload, created_at
	`, sessionID, seq, eventType, norm).Scan(&ev.ID, &ev.SessionID, &ev.Seq, &ev.EventType, &ev.Payload, &ev.CreatedAt)
	if err != nil {
		return SessionEvent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SessionEvent{}, err
	}
	return ev, nil
}

func (s *Store) ListEventsAfter(ctx context.Context, sessionID string, afterSeq int64, limit int) ([]SessionEvent, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, session_id, seq, event_type, payload, created_at
		FROM session_events
		WHERE session_id = $1 AND seq > $2
		ORDER BY seq ASC
		LIMIT $3
	`, sessionID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionEvent
	for rows.Next() {
		var ev SessionEvent
		if err := rows.Scan(&ev.ID, &ev.SessionID, &ev.Seq, &ev.EventType, &ev.Payload, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if out == nil {
		out = []SessionEvent{}
	}
	return out, rows.Err()
}

func (s *Store) SearchSessions(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []SearchResult{}, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	pattern := "%" + q + "%"
	rows, err := s.pool.Query(ctx, `
		WITH matched_events AS (
			SELECT DISTINCT ON (session_id)
				session_id,
				left(coalesce(payload->>'text', payload->>'title', ''), 160) AS snippet
			FROM session_events
			WHERE to_tsvector('simple', coalesce(payload->>'text', '') || ' ' || coalesce(payload->>'title', ''))
				@@ plainto_tsquery('simple', $1)
				OR coalesce(payload->>'text', '') ILIKE $2
				OR coalesce(payload->>'title', '') ILIKE $2
			ORDER BY session_id, seq DESC
		)
		SELECT `+sessionColumns+`, coalesce(me.snippet, s.last_message_preview)
		FROM sessions s
		LEFT JOIN matched_events me ON me.session_id = s.id
		WHERE s.archived = FALSE
		  AND (
			to_tsvector('simple', s.title) @@ plainto_tsquery('simple', $1)
			OR s.title ILIKE $2
			OR s.cwd ILIKE $2
			OR me.session_id IS NOT NULL
		  )
		ORDER BY s.pinned DESC, s.updated_at DESC
		LIMIT $3
	`, q, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []SearchResult
	for rows.Next() {
		var r SearchResult
		err := rows.Scan(
			&r.Session.ID, &r.Session.Title, &r.Session.Cwd, &r.Session.Status,
			&r.Session.ModelID, &r.Session.ThoughtLevel, &r.Session.Mode,
			&r.Session.ConfigOptions, &r.Session.AvailableCommands,
			&r.Session.ContextUsed, &r.Session.ContextSize,
			&r.Session.Pinned, &r.Session.Archived, &r.Session.UnreadCount,
			&r.Session.LastSeq, &r.Session.LastMessagePreview,
			&r.Session.CreatedAt, &r.Session.UpdatedAt,
			&r.Snippet,
		)
		if err != nil {
			return nil, err
		}
		if len(r.Session.ConfigOptions) == 0 {
			r.Session.ConfigOptions = json.RawMessage(`[]`)
		}
		if len(r.Session.AvailableCommands) == 0 {
			r.Session.AvailableCommands = json.RawMessage(`[]`)
		}
		results = append(results, r)
	}
	if results == nil {
		results = []SearchResult{}
	}
	return results, rows.Err()
}

func (s *Store) SavePushSub(ctx context.Context, sub PushSubscription) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO push_subscriptions (endpoint, p256dh, auth, user_agent)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (endpoint) DO UPDATE SET
			p256dh = EXCLUDED.p256dh,
			auth = EXCLUDED.auth,
			user_agent = EXCLUDED.user_agent
	`, sub.Endpoint, sub.P256DH, sub.Auth, sub.UserAgent)
	return err
}

func (s *Store) DeletePushSub(ctx context.Context, endpoint string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, endpoint)
	return err
}

func (s *Store) ListPushSubs(ctx context.Context) ([]PushSubscription, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT endpoint, p256dh, auth, user_agent, created_at
		FROM push_subscriptions
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushSubscription
	for rows.Next() {
		var sub PushSubscription
		if err := rows.Scan(&sub.Endpoint, &sub.P256DH, &sub.Auth, &sub.UserAgent, &sub.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	if out == nil {
		out = []PushSubscription{}
	}
	return out, rows.Err()
}

func (s *Store) GetKV(ctx context.Context, key string) (string, error) {
	var val string
	err := s.pool.QueryRow(ctx, `SELECT value FROM app_kv WHERE key = $1`, key).Scan(&val)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (s *Store) SetKV(ctx context.Context, key, value string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO app_kv (key, value, updated_at)
		VALUES ($1, $2, now())
		ON CONFLICT (key) DO UPDATE SET
			value = EXCLUDED.value,
			updated_at = now()
	`, key, value)
	return err
}
