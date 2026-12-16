-- AI providers: an Ollama server on another machine of the owner's, reached by the
-- Station over the LAN and woken with Wake-on-LAN when it is asleep.
CREATE TABLE ai_providers (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    url        TEXT NOT NULL,
    mac        TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX ai_providers_user_name ON ai_providers(user_id, name COLLATE NOCASE);
