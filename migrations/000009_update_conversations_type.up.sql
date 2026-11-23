BEGIN;

ALTER TABLE conversations
    ALTER COLUMN type SET NOT NULL,
    ADD CONSTRAINT chk_conversations_type check (type IN ('direct', 'group'));

COMMIT;