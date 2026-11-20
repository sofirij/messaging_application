CREATE TABLE objects (
    id                  SERIAL PRIMARY KEY,
    user_id             INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    object_key          TEXT NOT NULL UNIQUE,
    filename            TEXT NOT NULL,
    declared_type       TEXT NOT NULL
        CHECK (declared_type IN ('video', 'application', 'image', 'audio')),
    declared_size        BIGINT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'verified', 'attached', 'rejected', 'deleted')),
    created_at          TIMESTAMPTZ DEFAULT NOW(),
    updated_at          TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX idx_objects_status_updated_at ON objects(status, updated_at) WHERE status <> 'attached';