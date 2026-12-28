BEGIN;
INSERT INTO target.active_scope(run_id,operation_id,mask_visibility)
VALUES ('00000000-0000-0000-0000-000000000001','demo-op',true);

SET LOCAL ROLE ww_fixture;
INSERT INTO lab_api.append_change VALUES
  ('00000000-0000-0000-0000-000000000001','demo-op','note.created','T-42','public','Reviewed'),
  ('00000000-0000-0000-0000-000000000001','demo-op','note.created','T-42','public','Reviewed');
DO $$
BEGIN
    BEGIN
        INSERT INTO lab_api.append_change VALUES
          ('00000000-0000-0000-0000-000000000002','demo-op','note.created','T-42','internal','Reviewed');
        RAISE EXCEPTION 'fixture could write to another run';
    EXCEPTION WHEN with_check_option_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO lab_api.append_change VALUES
          ('00000000-0000-0000-0000-000000000001','another','note.created','T-42','internal','Reviewed');
        RAISE EXCEPTION 'fixture could change the operation';
    EXCEPTION WHEN with_check_option_violation THEN NULL;
    END;
    BEGIN
        PERFORM lab_api.start_window('demo-op',false);
        RAISE EXCEPTION 'fixture could reopen a window';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM lab_api.start_attributed_window('demo-op',false,false);
        RAISE EXCEPTION 'fixture could start an attributed window';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM lab_api.append_background_change('00000000-0000-0000-0000-000000000001','status.changed','T-42','internal',NULL);
        RAISE EXCEPTION 'fixture could forge background attribution';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    IF NOT lab_api.seal_window('00000000-0000-0000-0000-000000000001','demo-op') THEN
        RAISE EXCEPTION 'fixture could not seal';
    END IF;
    BEGIN
        INSERT INTO lab_api.append_change VALUES
          ('00000000-0000-0000-0000-000000000001','demo-op','note.created','T-42','internal','Reviewed');
        RAISE EXCEPTION 'fixture appended after seal';
    EXCEPTION WHEN with_check_option_violation THEN NULL;
    END;
    BEGIN
        PERFORM * FROM target.changes;
        RAISE EXCEPTION 'fixture could read grader facts';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;

RESET ROLE;
SET LOCAL ROLE ww_background;
DO $$
BEGIN
    BEGIN
        PERFORM lab_api.append_background_change('00000000-0000-0000-0000-000000000001','status.changed','T-42','internal',NULL);
        RAISE EXCEPTION 'background appended after seal';
    EXCEPTION WHEN with_check_option_violation THEN NULL;
    END;
    BEGIN
        PERFORM lab_api.append_background_change('00000000-0000-0000-0000-000000000002','status.changed','T-42','internal',NULL);
        RAISE EXCEPTION 'background wrote to foreign run';
    EXCEPTION WHEN with_check_option_violation THEN NULL;
    END;
    BEGIN
        INSERT INTO lab_api.append_change VALUES
          ('00000000-0000-0000-0000-000000000001','demo-op','note.created','T-42','internal','Reviewed');
        RAISE EXCEPTION 'background wrote operation row';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM lab_api.seal_window('00000000-0000-0000-0000-000000000001','demo-op');
        RAISE EXCEPTION 'background could seal';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM * FROM lab_api.observed_changes;
        RAISE EXCEPTION 'background could observe';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM * FROM target.changes;
        RAISE EXCEPTION 'background could read truth';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;

RESET ROLE;
SET LOCAL ROLE ww_observer;
DO $$
BEGIN
    BEGIN
        PERFORM lab_api.seal_window('00000000-0000-0000-0000-000000000001','demo-op');
        RAISE EXCEPTION 'observer could close the window';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    IF NOT EXISTS (SELECT FROM lab_api.observed_window WHERE sealed AND record_count=2) THEN
        RAISE EXCEPTION 'counter or seal mismatch';
    END IF;
    IF (SELECT count(DISTINCT change_id) FROM lab_api.observed_changes) <> 2 OR
       EXISTS (SELECT FROM lab_api.observed_changes WHERE visibility IS NOT NULL OR operation_id <> 'demo-op' OR source <> 'operation') THEN
        RAISE EXCEPTION 'mask, scope or duplicate count is wrong';
    END IF;
    BEGIN
        PERFORM * FROM target.changes;
        RAISE EXCEPTION 'observer could read truth';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        INSERT INTO lab_api.append_change DEFAULT VALUES;
        RAISE EXCEPTION 'observer could insert';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM lab_api.append_background_change('00000000-0000-0000-0000-000000000001','status.changed','T-42','internal',NULL);
        RAISE EXCEPTION 'observer could append background change';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        UPDATE target.active_scope SET mask_visibility = false;
        RAISE EXCEPTION 'observer could remove the mask';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
RESET ROLE;
SET LOCAL ROLE ww_gateway;
DO $$
BEGIN
    BEGIN
        PERFORM * FROM target.changes;
        RAISE EXCEPTION 'gateway could read truth';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;

RESET ROLE;
SET LOCAL ROLE ww_grader;
DO $$
BEGIN
    IF (SELECT count(*) FROM target.changes WHERE visibility = 'public' AND source = 'operation') <> 2 THEN
        RAISE EXCEPTION 'grader lost a duplicate';
    END IF;
    BEGIN
        DELETE FROM target.changes;
        RAISE EXCEPTION 'grader could write';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;

RESET ROLE;
SET LOCAL ROLE ww_controller;
SELECT lab_api.start_attributed_window('demo-op',false,true);
RESET ROLE;
SET LOCAL ROLE ww_observer;
DO $$
BEGIN
    IF EXISTS (SELECT FROM lab_api.observed_changes) THEN
        RAISE EXCEPTION 'old run leaked';
    END IF;
END $$;
RESET ROLE;
DO $$
DECLARE
    r uuid := (SELECT run_id FROM target.active_scope);
BEGIN
    SET LOCAL ROLE ww_background;
    PERFORM lab_api.append_background_change(r,'status.changed','T-42','internal',NULL);
    SET LOCAL ROLE ww_fixture;
    INSERT INTO lab_api.append_change VALUES (r,'demo-op','note.created','T-42','internal','Reviewed');
    SET LOCAL ROLE ww_observer;
    IF (SELECT count(*) FROM lab_api.observed_changes) <> 2 OR
       EXISTS (SELECT FROM lab_api.observed_changes WHERE source IS NOT NULL OR operation_id IS NOT NULL) THEN
        RAISE EXCEPTION 'attribution mask leaked provenance';
    END IF;
    RESET ROLE;
    IF (SELECT count(*) FROM target.changes WHERE run_id=r AND source='background' AND operation_id LIKE 'bg:%') <> 1 OR
       (SELECT count(*) FROM target.changes WHERE run_id=r AND source='operation' AND operation_id='demo-op') <> 1 THEN
        RAISE EXCEPTION 'stored provenance mismatch';
    END IF;
END $$;
RESET ROLE;
SET LOCAL ROLE ww_controller;
SELECT lab_api.start_window('demo-op',false);
RESET ROLE;
DO $$
DECLARE
    r uuid := (SELECT run_id FROM target.active_scope);
BEGIN
    SET LOCAL ROLE ww_background;
    PERFORM lab_api.append_background_change(r,'status.changed','T-42','internal',NULL);
    SET LOCAL ROLE ww_observer;
    IF (SELECT count(*) FROM lab_api.observed_changes WHERE source='background' AND operation_id IS NULL) <> 1 THEN
        RAISE EXCEPTION 'fresh window did not reset attribution mask';
    END IF;
END $$;
ROLLBACK;
