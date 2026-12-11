BEGIN;

UPDATE objects SET status = 'deleted' WHERE status = 'unattached';

ALTER TABLE objects DROP CONSTRAINT objects_status_check;

ALTER TABLE objects
    ADD CONSTRAINT objects_status_check
        CHECK ( status IN ('pending', 'verified', 'attached', 'rejected', 'deleted'));

COMMIT;