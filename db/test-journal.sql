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
-- The gateway sees its own supplied data, but no raw arguments may enter history.
INSERT INTO journal.proposals(workspace,run_id,task,slot,binding,payload,expires_at)
VALUES ('private-workspace','private-run','private-task','only',
        'private-subject'::bytea,'private-note-sentinel'::bytea,clock_timestamp()+interval '1 day');
RESET ROLE;
DO $$
BEGIN
    IF (SELECT count(*) FROM journal.events JOIN journal.streams USING(stream_id) WHERE run_id='private-run')<>2 THEN
        RAISE EXCEPTION 'committed proposal missing creation and policy events';
    END IF;
END $$;
-- Test actual writes in addition to inspecting the grants.
SET LOCAL ROLE ww_gateway;
DO $$
BEGIN
    IF (SELECT count(*) FROM journal.event_page('private-workspace','private-run',0,32))<>2 OR
       EXISTS (SELECT FROM journal.event_page('foreign','private-run',0,32)) OR
       EXISTS (SELECT FROM journal.event_page('private-workspace','private-run',0,33)) OR
       EXISTS (SELECT FROM journal.event_page('private-workspace','private-run',0,32) e
            WHERE row_to_json(e)::text LIKE '%private-%') THEN
        RAISE EXCEPTION 'wrong history scope, bound or redaction';
    END IF;
    BEGIN
        UPDATE journal.events SET kind='review.denied';
        RAISE EXCEPTION 'gateway can rewrite history';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        DELETE FROM journal.events;
        RAISE EXCEPTION 'gateway can delete history';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    BEGIN
        PERFORM journal.append_event(gen_random_uuid(),4,'dispatch.claimed');
        RAISE EXCEPTION 'gateway can forge events';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
RESET ROLE;
DO $$
DECLARE actor name;
BEGIN
    FOREACH actor IN ARRAY ARRAY['ww_reviewer','ww_gateway','ww_controller','ww_observer','ww_fixture','ww_background','ww_grader']
    LOOP
        IF has_table_privilege(actor,'journal.events','INSERT,UPDATE,DELETE,TRUNCATE') OR
           has_table_privilege(actor,'journal.streams','INSERT,UPDATE,DELETE,TRUNCATE') OR
           has_function_privilege(actor,'journal.append_event(uuid,integer,text,timestamptz,text,integer,text)','EXECUTE') THEN
            RAISE EXCEPTION 'role can change history directly';
        END IF;
        IF has_table_privilege(actor,'journal.read_queue','INSERT,UPDATE,DELETE,TRUNCATE') OR
           has_table_privilege(actor,'journal.acknowledgements','INSERT,UPDATE,DELETE,TRUNCATE') OR
           (actor<>'ww_reviewer' AND (
               has_function_privilege(actor,'journal.acknowledge(uuid,integer)','EXECUTE') OR
               has_function_privilege(actor,'journal.active_reviewer(text)','EXECUTE') OR
               has_function_privilege(actor,'journal.review_snapshot(text,text,integer)','EXECUTE') OR
               has_function_privilege(actor,'journal.review_stream_head(text,text)','EXECUTE') OR
               has_function_privilege(actor,'journal.review_events(text,text,bigint,integer)','EXECUTE'))) THEN
            RAISE EXCEPTION 'unexpected recovery privilege';
        END IF;
        IF actor<>'ww_gateway' AND (
            has_function_privilege(actor,'journal.take_reads(text,text,integer)','EXECUTE') OR
            has_function_privilege(actor,'journal.event_page(text,text,bigint,integer)','EXECUTE') OR
            has_function_privilege(actor,'journal.claim_dispatch(uuid,bytea,uuid)','EXECUTE') OR
            has_function_privilege(actor,'journal.record_observation(uuid,bytea,text,text,text,integer,uuid,integer)','EXECUTE')) THEN
            RAISE EXCEPTION 'non-gateway role can read history, claim or record a verdict';
        END IF;
    END LOOP;
END $$;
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
