BEGIN;

ALTER TABLE objects DROP CONSTRAINT objects_declared_type_check;
    
COMMIT;