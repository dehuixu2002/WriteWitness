BEGIN;
-- One task has one write slot under policy 7. A grant is spent exactly when
-- its immutable claim exists. A retry can never retrieve a previous win.
CREATE TABLE journal.task_locks (
    workspace text NOT NULL, run_id text NOT NULL, task text NOT NULL,
    PRIMARY KEY (workspace,run_id,task)
);
CREATE TABLE journal.dispatch_claims (
    handle uuid PRIMARY KEY REFERENCES journal.proposals(handle),
    grant_id uuid NOT NULL UNIQUE REFERENCES journal.decisions(grant_id),
    workspace text NOT NULL, run_id text NOT NULL, task text NOT NULL,
    claim_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    claimed_at timestamptz NOT NULL,
    UNIQUE (workspace,run_id,task)
);
-- First inspection only. Neither a duplicate request nor a second inspector
-- can replace an existing verdict or return its grant to the available pool.
CREATE TABLE journal.observations (
    handle uuid PRIMARY KEY REFERENCES journal.dispatch_claims(handle),
    verdict text NOT NULL CHECK (verdict IN ('CONFIRMED','CONFLICT','UNKNOWN','NO_EFFECT')),
    reason text NOT NULL,
    window_state text NOT NULL,
    changes smallint NOT NULL,
    recorded_at timestamptz NOT NULL,
    CHECK (CASE verdict
        WHEN 'CONFIRMED' THEN reason='exact_change' AND window_state='closed' AND changes=1
        WHEN 'NO_EFFECT' THEN reason='final_empty' AND window_state='closed' AND changes=0
        WHEN 'CONFLICT' THEN changes>0 AND reason IN ('wrong_ticket','wrong_visibility','wrong_body',
            'collateral_change','duplicate_creation') AND (reason<>'duplicate_creation' OR changes=2)
        WHEN 'UNKNOWN' THEN (window_state='unavailable' AND reason='observation_unavailable')
            OR (window_state IN ('closed','open') AND (reason IN ('missing_ticket','missing_body','missing_visibility',
              'incomplete_scope','incomplete_history','missing_identity','missing_note_id','inconsistent_change',
              'untrusted_observation','missing_fields') OR (window_state='open' AND reason='open_window')))
        ELSE false END)
);

CREATE FUNCTION journal.record_observation(op uuid, enrolled bytea, outcome text, why text, win text, total integer)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    claim journal.dispatch_claims%ROWTYPE;
    stamp timestamptz;
BEGIN
    SELECT c.* INTO claim FROM journal.dispatch_claims c JOIN journal.proposals p USING(handle)
        WHERE c.handle=op AND p.binding=enrolled;
    IF NOT FOUND THEN RETURN false; END IF;
    stamp:=clock_timestamp();
    INSERT INTO journal.observations VALUES(op,outcome,why,win,total,stamp) ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN false; END IF;
    PERFORM journal.append_event(op,5,'readback.observed',NULL,win,total);
    PERFORM journal.append_event(op,6,'verdict.'||outcome,NULL,'',-1,why);
    RETURN true;
END $$;
REVOKE ALL ON FUNCTION journal.record_observation(uuid,bytea,text,text,text,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.record_observation(uuid,bytea,text,text,text,integer) TO ww_gateway;

CREATE OR REPLACE VIEW journal.proposal_status WITH (security_barrier=true) AS
SELECT p.handle, CASE WHEN o.handle IS NOT NULL THEN 4 WHEN c.handle IS NOT NULL THEN 3 WHEN d.handle IS NULL THEN 1 ELSE 2 END AS version,
    CASE
        WHEN o.handle IS NOT NULL THEN o.verdict
        WHEN c.handle IS NOT NULL THEN 'DISPATCHING'
        WHEN d.decision='DENIED' THEN 'DENIED'
        WHEN p.expires_at<=clock_timestamp() THEN 'EXPIRED'
        WHEN (convert_from(p.binding,'UTF8')::jsonb->>'policyEpoch')::bigint IS DISTINCT FROM h.epoch THEN 'STALE'
        WHEN d.handle IS NULL THEN 'PENDING'
        WHEN d.epoch<>h.epoch OR r.assignment IS NULL THEN 'STALE'
        WHEN LEAST(d.valid_until,r.expires_at)<=clock_timestamp() THEN 'EXPIRED'
        ELSE 'APPROVED'
    END AS state
FROM journal.proposals p
CROSS JOIN journal.policy_head h
LEFT JOIN journal.decisions d USING(handle)
LEFT JOIN journal.reviewers r ON r.assignment=d.assignment AND r.workspace=p.workspace AND r.login=d.reviewer
LEFT JOIN journal.dispatch_claims c ON c.handle=p.handle
LEFT JOIN journal.observations o ON o.handle=p.handle;

CREATE FUNCTION journal.claim_dispatch(op uuid, enrolled bytea)
RETURNS bytea LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog, pg_temp
AS $$
DECLARE
    p journal.proposals%ROWTYPE;
    d journal.decisions%ROWTYPE;
    reviewer journal.reviewers%ROWTYPE;
    active_epoch bigint;
    t timestamptz;
BEGIN
    -- The initial read only selects the immutable scope for subsequent locks.
    SELECT * INTO p FROM journal.proposals WHERE handle=op AND binding=enrolled;
    IF NOT FOUND THEN RETURN NULL; END IF;
    SELECT epoch INTO active_epoch FROM journal.policy_head FOR SHARE;
    IF active_epoch IS DISTINCT FROM 7 THEN RETURN NULL; END IF;
    SELECT r.* INTO reviewer FROM journal.reviewers r JOIN journal.decisions g
      ON g.assignment=r.assignment AND g.reviewer=r.login
      WHERE g.handle=op AND r.workspace=p.workspace AND g.decision='APPROVED' FOR SHARE OF r;
    IF NOT FOUND THEN RETURN NULL; END IF;
    INSERT INTO journal.task_locks VALUES(p.workspace,p.run_id,p.task) ON CONFLICT DO NOTHING;
    PERFORM 1 FROM journal.task_locks WHERE workspace=p.workspace AND run_id=p.run_id AND task=p.task FOR UPDATE;
    PERFORM 1 FROM journal.proposals WHERE handle=op AND binding=enrolled FOR UPDATE;
    IF NOT FOUND THEN RETURN NULL; END IF;
    SELECT * INTO d FROM journal.decisions WHERE handle=op AND decision='APPROVED'
        AND epoch=active_epoch AND assignment=reviewer.assignment FOR UPDATE;
    IF NOT FOUND OR EXISTS (SELECT FROM journal.dispatch_claims
        WHERE workspace=p.workspace AND run_id=p.run_id AND task=p.task) THEN RETURN NULL; END IF;

    PERFORM 1 FROM journal.streams WHERE workspace=p.workspace AND run_id=p.run_id FOR UPDATE;
    t:=clock_timestamp();
    IF t>=LEAST(d.valid_until,reviewer.expires_at,p.expires_at) THEN RETURN NULL; END IF;
    INSERT INTO journal.dispatch_claims(handle,grant_id,workspace,run_id,task,claimed_at)
        VALUES(op,d.grant_id,p.workspace,p.run_id,p.task,t) ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN NULL; END IF;
    PERFORM journal.append_event(op,4,'dispatch.claimed');
    RETURN p.payload;
END $$;
REVOKE ALL ON FUNCTION journal.claim_dispatch(uuid,bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.claim_dispatch(uuid,bytea) TO ww_gateway;
COMMIT;
