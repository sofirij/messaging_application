BEGIN;

--Switch message_attachments (type, url, filename, size) for (object_id) referencing objects(id)
ALTER TABLE message_attachments ADD COLUMN object_id INT REFERENCES objects (id) ON DELETE CASCADE;

INSERT INTO objects (user_id, object_key, filename, declared_type, declared_size, status, purpose, created_at, updated_at)
SELECT m.sender_id, a.url, a.filename, NULL, 0, 'attached', 'attachment', m.created_at, m.created_at
FROM message_attachments a
JOIN messages m ON m.id = a.message_id;

UPDATE message_attachments a
SET object_id = o.id
FROM objects o
WHERE o.object_key = a.url;

ALTER TABLE message_attachments
    ALTER COLUMN object_id SET NOT NULL;

CREATE INDEX idx_message_attachments_object_id ON message_attachments (object_id);

--Switch users (avatar_url) for (avatar_id) referencing objects(id)
ALTER TABLE users ADD COLUMN avatar_id INT REFERENCES objects(id) ON DELETE SET NULL;

INSERT INTO objects (user_id, object_key, filename, declared_type, declared_size, status, purpose, created_at, updated_at)
SELECT u.id, u.avatar_url, u.avatar_url, NULL, 0, 'attached', 'avatar', u.created_at, u.created_at
FROM users u
WHERE u.avatar_url IS NOT NULL;

UPDATE users u
SET avatar_id = o.id
FROM objects o
WHERE o.object_key = u.avatar_url;

CREATE INDEX idx_users_avatar_id ON users (avatar_id);

--Switch conversations (avatar_url) for (avatar_id) referencing objects(id)
ALTER TABLE conversations ADD COLUMN avatar_id INT REFERENCES objects(id) ON DELETE SET NULL;

INSERT INTO objects (user_id, object_key, filename, declared_type, declared_size, status, purpose, created_at, updated_at)
SELECT c.created_by, c.avatar_url, c.avatar_url, NULL, 0, 'attached', 'avatar', c.created_at, c.created_at
FROM conversations c
WHERE c.avatar_url IS NOT NULL;

UPDATE conversations c
SET avatar_id = o.id
FROM objects o
WHERE o.object_key = c.avatar_url;

CREATE INDEX idx_conversations_avatar_id ON conversations (avatar_id);

COMMIT;