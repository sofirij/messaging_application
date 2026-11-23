BEGIN;

ALTER TABLE objects
    ALTER COLUMN declared_type SET NOT NULL;

ALTER TABLE users DROP COLUMN avatar_url;

ALTER TABLE conversations DROP COLUMN avatar_url;

ALTER TABLE message_attachments
    DROP COLUMN url,
    DROP COLUMN type,
    DROP COLUMN filename,
    DROP COLUMN size;

COMMIT;