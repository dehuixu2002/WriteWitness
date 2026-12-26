BEGIN;
SET LOCAL ROLE ww_gateway;
INSERT INTO journal.operations(run_id, operation_id)
VALUES ('00000000-0000-0000-0000-000000000001', 'demo-op');
DO $$
BEGIN
    IF (SELECT count(*) FROM journal.operations WHERE operation_id = 'demo-op') <> 1 THEN
        RAISE EXCEPTION 'missing operation';
    END IF;
    BEGIN
        DELETE FROM journal.operations;
        RAISE EXCEPTION 'gateway could delete operations';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
RESET ROLE;
SET LOCAL ROLE ww_observer;
DO $$
BEGIN
    BEGIN
        PERFORM * FROM journal.operations;
        RAISE EXCEPTION 'observer could read operations';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
ROLLBACK;
