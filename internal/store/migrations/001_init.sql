CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sessions (
    id                   TEXT PRIMARY KEY,
    title                TEXT NOT NULL DEFAULT '',
    cwd                  TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'idle',
    model_id             TEXT NOT NULL DEFAULT '',
    thought_level        TEXT NOT NULL DEFAULT '',
    mode                 TEXT NOT NULL DEFAULT 'default',
    config_options       JSONB NOT NULL DEFAULT '[]'::jsonb,
    available_commands   JSONB NOT NULL DEFAULT '[]'::jsonb,
    context_used         BIGINT NOT NULL DEFAULT 0,
    context_size         BIGINT NOT NULL DEFAULT 0,
    pinned               BOOLEAN NOT NULL DEFAULT FALSE,
    archived             BOOLEAN NOT NULL DEFAULT FALSE,
    unread_count         INT NOT NULL DEFAULT 0,
    last_seq             BIGINT NOT NULL DEFAULT 0,
    last_message_preview TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_sessions_updated_at ON sessions (pinned DESC, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_sessions_title_fts ON sessions USING GIN (to_tsvector('simple', title));

CREATE TABLE IF NOT EXISTS session_events (
    id         BIGSERIAL PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    seq        BIGINT NOT NULL,
    event_type TEXT NOT NULL,
    payload    JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (session_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_session_events_session_seq ON session_events (session_id, seq);
CREATE INDEX IF NOT EXISTS idx_session_events_fts ON session_events USING GIN (
    to_tsvector('simple', coalesce(payload->>'text', '') || ' ' || coalesce(payload->>'title', ''))
);

CREATE TABLE IF NOT EXISTS push_subscriptions (
    endpoint   TEXT PRIMARY KEY,
    p256dh     TEXT NOT NULL,
    auth       TEXT NOT NULL,
    user_agent TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS app_kv (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
