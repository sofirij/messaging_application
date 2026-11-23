BEGIN;

-- message_attachments: re-add as nullable, fill from objects, then restore NOT NULL
ALTER TABLE message_attachments
    ADD COLUMN url      TEXT,
    ADD COLUMN type     TEXT,
    ADD COLUMN filename TEXT,
    ADD COLUMN size     BIGINT;

UPDATE message_attachments a
SET url      = o.object_key,
    type     = o.declared_type,
    filename = o.filename,
    size     = o.declared_size
FROM objects o
WHERE o.id = a.object_id;

ALTER TABLE message_attachments
    ALTER COLUMN url      SET NOT NULL,
    ALTER COLUMN filename SET NOT NULL,
    ALTER COLUMN size     SET NOT NULL;

-- users and conversations: re-add avatar_url and fill from objects
ALTER TABLE users ADD COLUMN avatar_url TEXT;

UPDATE users u
SET avatar_url = o.object_key
FROM objects o
WHERE o.id = u.avatar_id;

ALTER TABLE conversations ADD COLUMN avatar_url TEXT;

UPDATE conversations c
SET avatar_url = o.object_key
FROM objects o
WHERE o.id = c.avatar_id;

-- objects: allow NULL type again
ALTER TABLE objects
    ALTER COLUMN declared_type DROP NOT NULL;

COMMIT;