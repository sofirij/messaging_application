BEGIN;

ALTER TABLE message_attachments DROP COLUMN object_id;

ALTER TABLE users DROP COLUMN avatar_id;

ALTER TABLE conversations DROP COLUMN avatar_id;

DELETE FROM objects;

COMMIT;