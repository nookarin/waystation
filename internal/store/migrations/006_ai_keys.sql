-- API keys for other apps (OpenAI-compatible access to one AI provider). Only a
-- hash of the key is stored; the key itself is shown once, when it is created.
CREATE TABLE ai_keys (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id  TEXT NOT NULL REFERENCES ai_providers(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    key_hash     TEXT NOT NULL UNIQUE,
    prefix       TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    expires_at   INTEGER
);
CREATE UNIQUE INDEX ai_keys_user_name ON ai_keys(user_id, name COLLATE NOCASE);
