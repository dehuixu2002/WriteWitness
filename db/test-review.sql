BEGIN;
-- Role switching narrows privileges while retaining the authenticated login.
-- The isolated smoke suite also uses two real, independent reviewer sessions.
INSERT INTO journal.reviewers(login,workspace,expires_at)
VALUES (session_user,'demo',clock_timestamp()+interval '100 seconds');
INSERT INTO journal.proposals(workspace,run_id,task,slot,handle,binding,payload,expires_at)
SELECT 'demo','run','task','slot-'||i,
       ('00000000-0000-4000-8000-00000000000'||i)::uuid,
       convert_to(jsonb_build_object('workspace','demo','run','run','task','task','slot','slot-'||i,
         'role','assistant','subject','alice','route','ticket.add_note','targetVersion',CASE WHEN i=8 THEN 12 ELSE 7 END,
         'toolRevision','note.v1','verifier',CASE WHEN i=7 THEN 'not.registered' ELSE 'verifier.v1' END,'policyEpoch',7,
         'expiresAt',extract(epoch FROM deadline)::bigint)::text,'UTF8'),
       convert_to(jsonb_build_object('ticket','T-42','visibility','internal',
         'body',CASE WHEN i=5 THEN 'Reviewed ' ELSE 'Reviewed' END)::text,'UTF8'),deadline
FROM (SELECT i,date_trunc('second',clock_timestamp())+
      CASE WHEN i=3 THEN interval '-1 second' ELSE interval '10 minutes' END AS deadline
      FROM generate_series(1,8) AS i) examples;

SET LOCAL ROLE ww_reviewer;
DO $$
BEGIN
    IF journal.decide('00000000-0000-4000-8000-000000000001',2,'approve')<>'STALE' OR
       journal.decide('00000000-0000-4000-8000-000000000001',1,'approve')<>'APPROVED' THEN
        RAISE EXCEPTION 'version guard failed';
    END IF;
    IF journal.decide('00000000-0000-4000-8000-000000000001',1,'reject')<>'STALE' THEN
        RAISE EXCEPTION 'decision could be replaced';
    END IF;
    IF journal.decide('00000000-0000-4000-8000-000000000002',1,'reject')<>'DENIED' THEN
        RAISE EXCEPTION 'reject failed';
    END IF;
    IF journal.decide('00000000-0000-4000-8000-000000000003',1,'approve')<>'EXPIRED' THEN
        RAISE EXCEPTION 'expired task approved';
    END IF;
    IF journal.decide('00000000-0000-4000-8000-000000000005',1,'approve')<>'OUT_OF_SCOPE' THEN
        RAISE EXCEPTION 'changed body approved';
    END IF;
    IF journal.decide('00000000-0000-4000-8000-000000000007',1,'approve')<>'OUT_OF_SCOPE'
       OR journal.decide('00000000-0000-4000-8000-000000000008',1,'approve')<>'OUT_OF_SCOPE' THEN
        RAISE EXCEPTION 'unregistered profile or wrong baseline approved';
    END IF;
    IF has_table_privilege('ww_gateway','journal.write_profiles','INSERT,UPDATE,DELETE') OR
       has_table_privilege('ww_reviewer','journal.write_profiles','INSERT,UPDATE,DELETE') THEN
        RAISE EXCEPTION 'application role can change write profiles';
    END IF;
END $$;
RESET ROLE;
DO $$
BEGIN
    IF (SELECT count(*) FROM journal.decisions)<>2 OR (SELECT count(grant_id) FROM journal.decisions)<>1
       OR NOT EXISTS (SELECT FROM journal.decisions d JOIN journal.reviewers r USING(assignment)
                      WHERE d.reviewer=session_user AND d.valid_until=r.expires_at) THEN
        RAISE EXCEPTION 'wrong grant count, actor or expiry';
    END IF;
END $$;
-- Roll the claim, projection, consumed grant, and cursor back together.
SAVEPOINT before_claim;
SET LOCAL ROLE ww_gateway;
DO $$
DECLARE
    approved uuid := '00000000-0000-4000-8000-000000000001';
    rejected uuid := '00000000-0000-4000-8000-000000000002';
    scope bytea;
BEGIN
    SELECT binding INTO scope FROM journal.proposals WHERE handle=approved;
    IF journal.claim_dispatch(approved,'invalid'::bytea,'11111111-0000-4000-8000-000000000001') IS NOT NULL OR
       journal.claim_dispatch(rejected,(SELECT binding FROM journal.proposals WHERE handle=rejected),'11111111-0000-4000-8000-000000000001') IS NOT NULL THEN
        RAISE EXCEPTION 'cross-scope or denied claim';
    END IF;
    IF journal.claim_dispatch(approved,scope,'11111111-0000-4000-8000-000000000001') IS NULL THEN RAISE EXCEPTION 'no winner'; END IF;
    IF journal.claim_dispatch(approved,scope,'11111111-0000-4000-8000-000000000001') IS NOT NULL THEN RAISE EXCEPTION 'repeat winner'; END IF;
    IF (SELECT state FROM journal.proposal_status WHERE handle=approved)<>'DISPATCHING' THEN
        RAISE EXCEPTION 'claim projection missing';
    END IF;
    BEGIN
        DELETE FROM journal.dispatch_claims;
        RAISE EXCEPTION 'gateway can restore a spent grant';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
RESET ROLE;
DO $$
BEGIN
    IF (SELECT count(*) FROM journal.events)<>19 OR (SELECT last_seq FROM journal.streams)<>19 THEN
        RAISE EXCEPTION 'non-atomic claim event';
    END IF;
END $$;
SET LOCAL ROLE ww_gateway;
DO $$
DECLARE
    op uuid := '00000000-0000-4000-8000-000000000001';
    scope bytea;
BEGIN
    SELECT binding INTO scope FROM journal.proposals WHERE handle=op;
    IF journal.record_observation(op,'wrong'::bytea,'CONFIRMED','exact_change','closed',1,'11111111-0000-4000-8000-000000000001',0) OR
       journal.record_observation('00000000-0000-4000-8000-000000000002',scope,'NO_EFFECT','final_empty','closed',0,'11111111-0000-4000-8000-000000000001',0) THEN
        RAISE EXCEPTION 'unbound inspection accepted';
    END IF;
    BEGIN
        PERFORM journal.record_observation(op,scope,'CONFIRMED','exact_change','open',1,'11111111-0000-4000-8000-000000000001',0);
        RAISE EXCEPTION 'accepted confirmation without closure';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    BEGIN
        PERFORM journal.record_observation(op,scope,'UNKNOWN','private_sentinel','closed',0,'11111111-0000-4000-8000-000000000001',0);
        RAISE EXCEPTION 'accepted free-form event reason';
    EXCEPTION WHEN check_violation THEN NULL;
    END;
    IF NOT journal.record_observation(op,scope,'UNKNOWN','open_window','open',0,'11111111-0000-4000-8000-000000000001',0) THEN
        RAISE EXCEPTION 'inspection missing';
    END IF;
    IF journal.record_observation(op,scope,'CONFIRMED','exact_change','closed',1,'11111111-0000-4000-8000-000000000001',0) OR
       journal.claim_dispatch(op,scope,'11111111-0000-4000-8000-000000000001') IS NOT NULL OR
       (SELECT state FROM journal.proposal_status WHERE handle=op)<>'UNKNOWN' THEN
        RAISE EXCEPTION 'inspection overwritten or claim reopened';
    END IF;
    BEGIN
        DELETE FROM journal.observations;
        RAISE EXCEPTION 'gateway erased evidence';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
END $$;
RESET ROLE;
DO $$
BEGIN
    IF (SELECT last_seq FROM journal.streams)<>21 OR
        NOT EXISTS(SELECT FROM journal.events WHERE seq=20 AND kind='readback.observed'
            AND window_state='open' AND changes=0) OR
        NOT EXISTS(SELECT FROM journal.events WHERE seq=21 AND kind='verdict.UNKNOWN' AND reason='open_window') THEN
        RAISE EXCEPTION 'inspection event missing';
    END IF;
END $$;
-- Advance only the disposable owner's clock for deterministic lease races.
SAVEPOINT unknown_read;
DO $$
DECLARE
    op uuid := '00000000-0000-4000-8000-000000000001';
    scope bytea := (SELECT binding FROM journal.proposals WHERE handle=op);
    target_run uuid := '11111111-0000-4000-8000-000000000001';
BEGIN
    UPDATE journal.read_queue SET due_at='-infinity';
    IF EXISTS(SELECT FROM journal.take_reads('other','run',1)) OR
       EXISTS(SELECT FROM journal.take_reads('demo','other',1)) OR
       EXISTS(SELECT FROM journal.take_reads('demo','run',9)) OR
       EXISTS(SELECT FROM journal.take_reads('demo','run',NULL)) THEN
        RAISE EXCEPTION 'unbounded or unscoped recovery';
    END IF;
    FOR g IN 1..2 LOOP
        UPDATE journal.read_queue SET due_at='-infinity';
        IF (SELECT lease FROM journal.take_reads('demo','run',1)) IS DISTINCT FROM g OR
            EXISTS(SELECT FROM journal.take_reads('demo','run',1)) THEN
            RAISE EXCEPTION 'lease not exclusive';
        END IF;
    END LOOP;
    IF journal.record_observation(op,scope,'NO_EFFECT','final_empty','closed',0,target_run,1) OR
       journal.record_observation(op,scope,'NO_EFFECT','final_empty','closed',0,gen_random_uuid(),2) OR
       NOT journal.record_observation(op,scope,'CONFIRMED','exact_change','closed',1,target_run,2) THEN
        RAISE EXCEPTION 'wrong generation or target window accepted';
    END IF;
    IF journal.record_observation(op,scope,'NO_EFFECT','final_empty','closed',0,target_run,1) OR
       EXISTS(SELECT FROM journal.read_queue) OR
       NOT EXISTS(SELECT FROM journal.proposal_status WHERE handle=op AND state='CONFIRMED' AND version=5)
       OR (SELECT count(*) FROM journal.observations)<>2 THEN
        RAISE EXCEPTION 'late result changed terminal evidence';
    END IF;
END $$;
ROLLBACK TO unknown_read;
DO $$
BEGIN
    FOR g IN 1..3 LOOP
        UPDATE journal.read_queue SET due_at='-infinity';
        IF (SELECT lease FROM journal.take_reads('demo','run',1)) IS DISTINCT FROM g THEN
            RAISE EXCEPTION 'missing read lease';
        END IF;
    END LOOP;
    UPDATE journal.read_queue SET due_at='-infinity';
    IF EXISTS (SELECT FROM journal.take_reads('demo','run',1)) THEN RAISE EXCEPTION 'fourth lease'; END IF;
    IF EXISTS (SELECT FROM journal.read_queue) OR
       NOT EXISTS (SELECT FROM journal.proposal_status WHERE state='UNKNOWN' AND disposition='required') THEN
        RAISE EXCEPTION 'lost final reader stalled recovery';
    END IF;
END $$;
SET LOCAL ROLE ww_reviewer;
DO $$
DECLARE op uuid := '00000000-0000-4000-8000-000000000001';
BEGIN
    IF journal.acknowledge(op,4)<>'STALE' THEN RAISE EXCEPTION 'stale review accepted'; END IF;
    IF journal.acknowledge(op,5)<>'ACKNOWLEDGED' THEN RAISE EXCEPTION 'review missing'; END IF;
    IF journal.acknowledge(op,5)<>'STALE' THEN RAISE EXCEPTION 'repeat review accepted'; END IF;
    IF NOT EXISTS(SELECT FROM journal.review_cards WHERE handle=op AND state='UNKNOWN'
           AND disposition='acknowledged' AND version=6) THEN
        RAISE EXCEPTION 'review changed verdict or ignored version';
    END IF;
    IF journal.active_reviewer('demo') IS NULL OR journal.active_reviewer('foreign') IS NOT NULL THEN
        RAISE EXCEPTION 'active_reviewer scope mismatch';
    END IF;
    IF (SELECT count(*) FROM journal.review_snapshot('demo','run',64) WHERE watermark=25) <> 8 OR
       EXISTS(SELECT FROM journal.review_snapshot('foreign','run',64)) OR
       EXISTS(SELECT FROM journal.review_snapshot('demo','run',65)) THEN
        RAISE EXCEPTION 'review_snapshot scope, bound or watermark mismatch';
    END IF;
    IF NOT EXISTS(SELECT FROM journal.review_stream_head('demo','run') WHERE last_seq=25 AND total_proposals=8) OR
       EXISTS(SELECT FROM journal.review_stream_head('foreign','run')) OR
       (SELECT count(*) FROM journal.review_events('demo','run',20,32)) <> 5 OR
       EXISTS(SELECT FROM journal.review_events('foreign','run',0,32)) OR
       EXISTS(SELECT FROM journal.review_events('demo','run',0,33)) THEN
        RAISE EXCEPTION 'review_events scope, bound or watermark mismatch';
    END IF;
END $$;
RESET ROLE;
ROLLBACK TO before_claim;
DO $$
BEGIN
    IF EXISTS (SELECT FROM journal.observations) OR (SELECT count(*) FROM journal.events)<>18 OR (SELECT last_seq FROM journal.streams)<>18 OR
       EXISTS (SELECT FROM journal.dispatch_claims) OR EXISTS (SELECT FROM journal.task_locks) THEN
        RAISE EXCEPTION 'rollback retained claim data';
    END IF;
END $$;
SAVEPOINT lost_authority;
UPDATE journal.reviewers SET expires_at=clock_timestamp()-interval '1 second';
SET LOCAL ROLE ww_gateway;
DO $$
BEGIN
    IF EXISTS (SELECT FROM journal.proposals WHERE journal.claim_dispatch(handle,binding,'11111111-0000-4000-8000-000000000001') IS NOT NULL)
        THEN RAISE EXCEPTION 'expired or revoked reviewer issued a claim'; END IF;
END $$;
ROLLBACK TO lost_authority;
SAVEPOINT lost_authority;
DELETE FROM journal.reviewers WHERE login=session_user;
SET LOCAL ROLE ww_gateway;
DO $$
BEGIN
    IF EXISTS (SELECT FROM journal.proposals WHERE journal.claim_dispatch(handle,binding,'11111111-0000-4000-8000-000000000001') IS NOT NULL)
        THEN RAISE EXCEPTION 'expired or revoked reviewer issued a claim'; END IF;
END $$;
ROLLBACK TO lost_authority;
UPDATE journal.policy_head SET epoch=8;
SET LOCAL ROLE ww_gateway;
DO $$
BEGIN
    IF EXISTS (SELECT FROM journal.proposals WHERE journal.claim_dispatch(handle,binding,'11111111-0000-4000-8000-000000000001') IS NOT NULL)
        THEN RAISE EXCEPTION 'retired policy issued a claim'; END IF;
END $$;
RESET ROLE;
SET LOCAL ROLE ww_reviewer;
DO $$
BEGIN
    IF journal.decide('00000000-0000-4000-8000-000000000004',1,'approve')<>'STALE'
       OR (SELECT state FROM journal.review_cards WHERE handle='00000000-0000-4000-8000-000000000001')<>'STALE' THEN
        RAISE EXCEPTION 'old policy accepted';
    END IF;
END $$;
RESET ROLE;
UPDATE journal.reviewers SET expires_at=clock_timestamp()-interval '1 second';
SET LOCAL ROLE ww_reviewer;
DO $$
BEGIN
    IF EXISTS (SELECT FROM journal.review_cards)
       OR journal.active_reviewer('demo') IS NOT NULL
       OR EXISTS (SELECT FROM journal.review_snapshot('demo','run',64))
       OR journal.decide('00000000-0000-4000-8000-000000000006',1,'approve')<>'EXPIRED' THEN
        RAISE EXCEPTION 'expired session retained authority';
    END IF;
END $$;
RESET ROLE;
ROLLBACK;
