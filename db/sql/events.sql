BEGIN;
-- One ordering domain per workspace/run. Exports use only its opaque ID.
CREATE TABLE journal.streams (
    workspace text NOT NULL,
    run_id text NOT NULL,
    stream_id uuid UNIQUE NOT NULL DEFAULT gen_random_uuid(),
    last_seq bigint NOT NULL DEFAULT 0 CHECK (last_seq>=0),
    checksum text NOT NULL DEFAULT '',
    PRIMARY KEY (workspace,run_id)
);
CREATE TABLE journal.events (
    stream_id uuid NOT NULL REFERENCES journal.streams(stream_id),
    seq bigint NOT NULL CHECK (seq>0),
    handle uuid NOT NULL REFERENCES journal.proposals(handle),
    stage smallint NOT NULL,
    kind text NOT NULL,
    occurred_us bigint NOT NULL CHECK (occurred_us>0),
    deadline_us bigint NOT NULL CHECK (deadline_us>=0),
    window_state text NOT NULL,
    changes smallint NOT NULL,
    reason text NOT NULL,
    PRIMARY KEY (stream_id,seq),
    UNIQUE (handle,stage),
    CHECK ((stage=1 AND kind='proposal.created')
        OR (stage=2 AND kind='policy.review_required')
        OR (stage=3 AND kind IN ('review.approved','review.denied'))
        OR (stage=4 AND kind='dispatch.claimed')
        OR (stage IN (5,7,9,11) AND kind='readback.observed')
        OR (stage IN (7,9,11,13) AND kind='review.required')
        OR (stage IN (8,10,12,14) AND kind='review.acknowledged')
        OR (stage IN (6,8,10,12) AND kind IN ('verdict.CONFIRMED','verdict.NO_EFFECT','verdict.CONFLICT','verdict.UNKNOWN'))),
    CHECK ((deadline_us>0)=(kind IN ('proposal.created','review.approved'))),
    CHECK ((kind='readback.observed' AND ((window_state='unavailable' AND changes=-1)
           OR (window_state IN ('open','closed') AND changes BETWEEN 0 AND 2)))
        OR (kind<>'readback.observed' AND window_state='' AND changes=-1)),
    CHECK ((kind LIKE 'verdict.%' AND reason IN ('exact_change','final_empty','wrong_ticket','wrong_visibility','wrong_body',
        'duplicate_creation','collateral_change','observation_unavailable','missing_visibility','missing_body',
        'missing_ticket','missing_note_id','open_window','incomplete_history','missing_identity','inconsistent_change',
        'incomplete_scope','missing_fields','untrusted_observation')) OR (kind NOT LIKE 'verdict.%' AND reason=''))
);

-- Called only from owner-controlled triggers/functions. The row lock lasts
-- through commit. Rolling back the write rolls back both the head and event.
CREATE FUNCTION journal.append_event(op uuid, step integer, action text,
    deadline timestamptz DEFAULT NULL, win text DEFAULT '', total integer DEFAULT -1, why text DEFAULT '')
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    s journal.streams%ROWTYPE;
    at_us bigint;
    until_us bigint := coalesce((extract(epoch FROM deadline)*1000000)::bigint,0);
    line text;
BEGIN
    IF step=1 THEN
        INSERT INTO journal.streams(workspace,run_id)
            SELECT workspace,run_id FROM journal.proposals WHERE handle=op ON CONFLICT DO NOTHING;
    END IF;
    SELECT h.* INTO STRICT s FROM journal.streams h JOIN journal.proposals p USING(workspace,run_id)
        WHERE p.handle=op FOR UPDATE OF h;
    IF step>1 AND NOT EXISTS (SELECT FROM journal.events WHERE handle=op AND stage=step-1
            AND (step<>4 OR kind='review.approved')
            AND (step<=6 OR CASE
                WHEN action='review.acknowledged' THEN kind='review.required'
                WHEN step%2=1 THEN kind='verdict.UNKNOWN'
                ELSE kind='readback.observed' END)) THEN
        RAISE EXCEPTION 'missing prerequisite event';
    END IF;
    at_us:=(extract(epoch FROM clock_timestamp())*1000000)::bigint;
    s.last_seq:=s.last_seq+1;
    INSERT INTO journal.events VALUES(s.stream_id,s.last_seq,op,step,action,at_us,until_us,win,total,why);
    -- All fields are fixed codes, UUIDs or integers. No user text is hashed or emitted.
    line:=concat_ws('|',s.checksum,s.stream_id,s.last_seq,op,step,action,at_us,until_us,win,total,why);
    UPDATE journal.streams SET last_seq=s.last_seq,checksum=encode(sha256(convert_to(line,'UTF8')),'hex')
        WHERE stream_id=s.stream_id;
END $$;
REVOKE ALL ON FUNCTION journal.append_event(uuid,integer,text,timestamptz,text,integer,text) FROM PUBLIC;

CREATE FUNCTION journal.log_proposal() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    PERFORM journal.append_event(NEW.handle,1,'proposal.created',NEW.expires_at);
    PERFORM journal.append_event(NEW.handle,2,'policy.review_required');
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION journal.log_proposal() FROM PUBLIC;
CREATE TRIGGER proposal_history AFTER INSERT ON journal.proposals
    FOR EACH ROW EXECUTE FUNCTION journal.log_proposal();

CREATE FUNCTION journal.log_decision() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    PERFORM journal.append_event(NEW.handle,3,
        CASE WHEN NEW.decision='APPROVED' THEN 'review.approved' ELSE 'review.denied' END,
        NEW.valid_until);
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION journal.log_decision() FROM PUBLIC;
CREATE TRIGGER decision_history AFTER INSERT ON journal.decisions
    FOR EACH ROW EXECUTE FUNCTION journal.log_decision();

-- The trusted gateway can page one stream. Exclude enrollment, payload,
-- workspace/run names, user identity, grant, auth, target and grader details.
CREATE FUNCTION journal.event_page(ws text, rid text, after_seq bigint, page_size integer)
RETURNS TABLE(stream_id uuid, last_seq bigint, as_of_us bigint, checksum text,
    seq bigint, handle uuid, stage smallint, kind text, occurred_us bigint, deadline_us bigint,
    window_state text, changes smallint, reason text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT s.stream_id,s.last_seq,t.us,encode(sha256(convert_to(s.checksum||'|'||t.us::text,'UTF8')),'hex'),
        e.seq,e.handle,e.stage,e.kind,e.occurred_us,e.deadline_us,e.window_state,e.changes,e.reason
    FROM journal.streams s JOIN journal.events e ON e.stream_id=s.stream_id
    CROSS JOIN (SELECT (extract(epoch FROM transaction_timestamp())*1000000)::bigint AS us) t
    WHERE s.workspace=ws AND s.run_id=rid AND e.seq>after_seq
        AND after_seq>=0 AND page_size BETWEEN 1 AND 32
    ORDER BY e.seq LIMIT greatest(0,least(page_size,32))
$$;
REVOKE ALL ON FUNCTION journal.event_page(text,text,bigint,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION journal.event_page(text,text,bigint,integer) TO ww_gateway;
COMMIT;
