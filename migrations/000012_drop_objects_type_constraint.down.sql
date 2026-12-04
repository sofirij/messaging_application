BEGIN;

UPDATE objects SET declared_type = split_part(declared_type, '/', 1);

ALTER TABLE objects
    ADD CONSTRAINT objects_declared_type_check
        CHECK ( declared_type  IN ('video', 'application', 'image', 'audio'));

COMMIT;