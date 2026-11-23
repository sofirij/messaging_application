BEGIN;

ALTER TABLE conversations
    DROP CONSTRAINT chk_conversations_type,
    ALTER COLUMN type DROP NOT NULL;

COMMIT;