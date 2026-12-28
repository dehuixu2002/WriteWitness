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
    target_run uuid NOT NULL,
    claimed_at timestamptz NOT NULL,
    UNIQUE (workspace,run_id,task)
);
-- Only the read lease moves. A claim never expires or returns a send right.
CREATE TABLE journal.read_queue (
    handle uuid PRIMARY KEY REFERENCES journal.dispatch_claims(handle),
    generation integer NOT NULL DEFAULT 0 CHECK (generation BETWEEN 0 AND 3),
    due_at timestamptz NOT NULL
);
CREATE INDEX due_reads ON journal.read_queue(due_at,handle);
CREATE TABLE journal.acknowledgements (
    handle uuid PRIMARY KEY REFERENCES journal.dispatch_claims(handle),
    reviewer name NOT NULL,
    acknowledged_at timestamptz NOT NULL
);
CREATE TABLE journal.observations (
    handle uuid NOT NULL REFERENCES journal.dispatch_claims(handle),
    generation integer NOT NULL CHECK (generation BETWEEN 0 AND 3),
    attempt integer NOT NULL CHECK (attempt BETWEEN 1 AND generation+1),
    PRIMARY KEY (handle,generation),
    UNIQUE (handle,attempt),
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

CREATE FUNCTION journal.record_observation(op uuid, enrolled bytea, outcome text, why text,
    win text, total integer, original_run uuid, expected integer)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    n integer;
BEGIN
    PERFORM 1 FROM journal.read_queue q JOIN journal.dispatch_claims c USING(handle)
        JOIN journal.proposals p USING(handle)
        WHERE q.handle=op AND p.binding=enrolled AND c.target_run=original_run
          AND q.generation=expected FOR UPDATE OF q;
    IF NOT FOUND OR EXISTS (SELECT FROM journal.observations WHERE handle=op AND generation=expected)
        THEN RETURN false; END IF;
    -- Lost leases consume generations without producing an observation.
    SELECT count(*)+1 INTO n FROM journal.observations WHERE handle=op;
    INSERT INTO journal.observations VALUES(op,expected,n,outcome,why,win,total,clock_timestamp())
        ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN false; END IF;
    PERFORM journal.append_event(op,3+2*n,'readback.observed',NULL,win,total);
    PERFORM journal.append_event(op,4+2*n,'verdict.'||outcome,NULL,'',-1,why);
    IF outcome='UNKNOWN' AND expected<3 THEN
        UPDATE journal.read_queue SET due_at=clock_timestamp()+interval '1 second' WHERE handle=op;
    ELSE
        DELETE FROM journal.read_queue WHERE handle=op;
        IF outcome='UNKNOWN' THEN
            PERFORM journal.append_event(op,5+2*n,'review.required');
        END IF;
    END IF;
    RETURN true;
END $$;
REVOKE ALL ON FUNCTION journal.record_observation(uuid,bytea,text,text,text,integer,uuid,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.record_observation(uuid,bytea,text,text,text,integer,uuid,integer) TO ww_gateway;

-- One scoped sweep. Never call a target while holding a queue lock.
CREATE FUNCTION journal.take_reads(ws text, rid text, batch integer)
RETURNS TABLE(operation uuid, original_run uuid, lease integer, enrolled bytea, note bytea)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    job record;
BEGIN
    IF batch IS NULL OR batch NOT BETWEEN 1 AND 8 THEN RETURN; END IF;
    FOR job IN SELECT q.handle,q.generation,c.target_run,p.binding,p.payload
        FROM journal.read_queue q JOIN journal.dispatch_claims c USING(handle)
        JOIN journal.proposals p USING(handle)
        WHERE c.workspace=ws AND c.run_id=rid AND q.due_at<=statement_timestamp()
        ORDER BY q.due_at,q.handle LIMIT batch FOR UPDATE OF q SKIP LOCKED
    LOOP
        IF job.generation=3 THEN
            -- The last reader died. Fence its eventual return and escalate.
            PERFORM journal.record_observation(job.handle,job.binding,'UNKNOWN',
                'observation_unavailable','unavailable',-1,job.target_run,3);
            CONTINUE;
        END IF;
        UPDATE journal.read_queue SET generation=job.generation+1,
            due_at=clock_timestamp()+interval '30 seconds' WHERE handle=job.handle;
        RETURN QUERY SELECT job.handle,job.target_run,job.generation+1,job.binding,job.payload;
    END LOOP;
END $$;
REVOKE ALL ON FUNCTION journal.take_reads(text,text,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.take_reads(text,text,integer) TO ww_gateway;

CREATE OR REPLACE VIEW journal.proposal_status WITH (security_barrier=true) AS
SELECT p.handle, CASE WHEN o.handle IS NOT NULL THEN 3+o.attempt+(a.handle IS NOT NULL)::integer WHEN c.handle IS NOT NULL THEN 3 WHEN d.handle IS NULL THEN 1 ELSE 2 END AS version,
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
    END AS state,
    CASE WHEN a.handle IS NOT NULL THEN 'acknowledged'
         WHEN o.verdict='UNKNOWN' AND o.generation=3 THEN 'required'
         ELSE '' END AS disposition
FROM journal.proposals p
CROSS JOIN journal.policy_head h
LEFT JOIN journal.decisions d USING(handle)
LEFT JOIN journal.reviewers r ON r.assignment=d.assignment AND r.workspace=p.workspace AND r.login=d.reviewer
LEFT JOIN journal.dispatch_claims c ON c.handle=p.handle
LEFT JOIN LATERAL (SELECT * FROM journal.observations WHERE handle=p.handle
    ORDER BY generation DESC LIMIT 1) o ON true
LEFT JOIN journal.acknowledgements a ON a.handle=p.handle;

CREATE OR REPLACE VIEW journal.review_cards WITH (security_barrier=true) AS
SELECT p.handle, s.version, s.state, p.binding, p.payload, p.expires_at, r.expires_at AS session_expires,
       h.epoch AS active_epoch, s.disposition
FROM journal.proposals p
JOIN journal.proposal_status s USING(handle)
JOIN journal.reviewers r ON r.workspace=p.workspace
CROSS JOIN journal.policy_head h
WHERE r.login=session_user AND r.expires_at>clock_timestamp();

CREATE FUNCTION journal.acknowledge(op uuid, expected integer)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    PERFORM 1 FROM journal.reviewers r JOIN journal.proposals p USING(workspace)
        WHERE p.handle=op AND r.login=session_user FOR SHARE OF r;
    IF NOT FOUND THEN RETURN 'UNAVAILABLE'; END IF;
    INSERT INTO journal.acknowledgements
        SELECT op,session_user,clock_timestamp() FROM journal.review_cards
        WHERE handle=op AND version=expected AND disposition='required' ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN 'STALE'; END IF;
    PERFORM journal.append_event(op,2*expected,'review.acknowledged');
    RETURN 'ACKNOWLEDGED';
END $$;
REVOKE ALL ON FUNCTION journal.acknowledge(uuid,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.acknowledge(uuid,integer) TO ww_reviewer;

-- Confirm the authenticated reviewer still holds an active assignment for ws.
CREATE FUNCTION journal.active_reviewer(ws text)
RETURNS timestamptz LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT expires_at FROM journal.reviewers
    WHERE login=session_user AND workspace=ws AND expires_at>clock_timestamp()
$$;
REVOKE ALL ON FUNCTION journal.active_reviewer(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.active_reviewer(text) TO ww_reviewer;

-- Read a redacted run queue summary and its stream watermark in one statement.
-- Callers cannot select another workspace or read private note bodies here.
-- total_count exposes overflow beyond batch (64 proposals * 2 creation events = 128).
CREATE FUNCTION journal.review_snapshot(ws text, rid text, batch integer DEFAULT 64)
RETURNS TABLE(stream_id uuid, watermark bigint, total_count bigint, handle uuid, version integer, state text,
    disposition text, task text, slot text, expires_at timestamptz, active_epoch bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT s.stream_id,s.last_seq,count(*) OVER (),p.handle,ps.version,ps.state,ps.disposition,
           p.task,p.slot,p.expires_at,h.epoch
    FROM journal.reviewers r
    JOIN journal.proposals p ON p.workspace=r.workspace AND p.run_id=rid
    JOIN journal.proposal_status ps ON ps.handle=p.handle
    LEFT JOIN journal.streams s ON s.workspace=p.workspace AND s.run_id=p.run_id
    CROSS JOIN journal.policy_head h
    WHERE r.login=session_user AND r.workspace=ws AND r.expires_at>clock_timestamp()
      AND batch BETWEEN 1 AND 64
    ORDER BY p.expires_at,p.handle
    LIMIT greatest(0,least(batch,64))
$$;
REVOKE ALL ON FUNCTION journal.review_snapshot(text,text,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.review_snapshot(text,text,integer) TO ww_reviewer;

-- Stream head and proposal count for ww_reviewer SSE backfill and reset checks.
CREATE FUNCTION journal.review_stream_head(ws text, rid text)
RETURNS TABLE(stream_id uuid, last_seq bigint, total_proposals bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT s.stream_id, s.last_seq,
           (SELECT count(*) FROM journal.proposals p WHERE p.workspace=r.workspace AND p.run_id=rid)
    FROM journal.reviewers r
    LEFT JOIN journal.streams s ON s.workspace=r.workspace AND s.run_id=rid
    WHERE r.login=session_user AND r.workspace=ws AND r.expires_at>clock_timestamp()
$$;
REVOKE ALL ON FUNCTION journal.review_stream_head(text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.review_stream_head(text,text) TO ww_reviewer;

-- Redacted ordered events after after_seq for the authenticated reviewer's workspace.
CREATE FUNCTION journal.review_events(ws text, rid text, after_seq bigint, page_size integer)
RETURNS TABLE(stream_id uuid, last_seq bigint, seq bigint, handle uuid, stage smallint,
    kind text, occurred_us bigint, window_state text, changes smallint, reason text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT s.stream_id,s.last_seq,e.seq,e.handle,e.stage,e.kind,e.occurred_us,e.window_state,e.changes,e.reason
    FROM journal.reviewers r
    JOIN journal.streams s ON s.workspace=r.workspace AND s.run_id=rid
    JOIN journal.events e ON e.stream_id=s.stream_id
    WHERE r.login=session_user AND r.workspace=ws AND r.expires_at>clock_timestamp()
      AND after_seq>=0 AND page_size BETWEEN 1 AND 32 AND e.seq>after_seq
    ORDER BY e.seq
    LIMIT greatest(0,least(page_size,32))
$$;
REVOKE ALL ON FUNCTION journal.review_events(text,text,bigint,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.review_events(text,text,bigint,integer) TO ww_reviewer;

CREATE FUNCTION journal.claim_dispatch(op uuid, enrolled bytea, original_run uuid)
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
    INSERT INTO journal.dispatch_claims(handle,grant_id,workspace,run_id,task,claimed_at,target_run)
        VALUES(op,d.grant_id,p.workspace,p.run_id,p.task,t,original_run) ON CONFLICT DO NOTHING;
    IF NOT FOUND THEN RETURN NULL; END IF;
    INSERT INTO journal.read_queue(handle,due_at) VALUES(op,t+interval '1 second');
    PERFORM journal.append_event(op,4,'dispatch.claimed');
    RETURN p.payload;
END $$;
REVOKE ALL ON FUNCTION journal.claim_dispatch(uuid,bytea,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.claim_dispatch(uuid,bytea,uuid) TO ww_gateway;
COMMIT;
