BEGIN;
CREATE TABLE journal.policy_head (
    singleton boolean PRIMARY KEY CHECK (singleton),
    epoch bigint NOT NULL CHECK (epoch > 0)
);
INSERT INTO journal.policy_head VALUES (true, 7);

-- Only the owner installs profiles. A verifier revision selects one exact
-- immutable target contract, never a caller-provided authorization predicate.
CREATE TABLE journal.write_profiles (
    verifier text PRIMARY KEY,
    ticket text NOT NULL CHECK (ticket ~ '^T-[0-9]{1,32}$' AND ticket<>'T-99'),
    visibility text NOT NULL CHECK (visibility='internal'),
    body text NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 512),
    baseline integer NOT NULL CHECK (baseline>0)
);
INSERT INTO journal.write_profiles VALUES ('verifier.v1','T-42','internal','Reviewed',7);

CREATE TABLE journal.reviewers (
    login name NOT NULL,
    workspace text NOT NULL,
    assignment uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (login,workspace)
);

-- The handle is a foreign key to an append-only binding, including exact content.
CREATE TABLE journal.decisions (
    handle uuid PRIMARY KEY REFERENCES journal.proposals(handle),
    decision text NOT NULL CHECK (decision IN ('APPROVED','DENIED')),
    reviewer name NOT NULL,
    assignment uuid NOT NULL,
    epoch bigint NOT NULL,
    decided_at timestamptz NOT NULL,
    grant_id uuid UNIQUE,
    valid_until timestamptz,
    CHECK ((decision='APPROVED' AND grant_id IS NOT NULL AND valid_until IS NOT NULL AND valid_until>decided_at)
        OR (decision='DENIED' AND grant_id IS NULL AND valid_until IS NULL))
);

CREATE VIEW journal.proposal_status WITH (security_barrier=true) AS
SELECT p.handle, CASE WHEN d.handle IS NULL THEN 1 ELSE 2 END AS version,
    CASE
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
LEFT JOIN journal.reviewers r ON r.assignment=d.assignment AND r.workspace=p.workspace AND r.login=d.reviewer;

CREATE VIEW journal.review_cards WITH (security_barrier=true) AS
SELECT p.handle, s.version, s.state, p.binding, p.payload, p.expires_at, r.expires_at AS session_expires,
       h.epoch AS active_epoch
FROM journal.proposals p
JOIN journal.proposal_status s USING(handle)
JOIN journal.reviewers r ON r.workspace=p.workspace
CROSS JOIN journal.policy_head h
WHERE r.login=session_user AND r.expires_at>clock_timestamp();

-- No caller can supply the reviewer identity, expiry, grant ID or epoch.
CREATE FUNCTION journal.decide(op uuid, expected integer, choice text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog, pg_temp
AS $$
DECLARE
    p journal.proposals%ROWTYPE;
    reviewer journal.reviewers%ROWTYPE;
    current_epoch bigint;
    at_time timestamptz;
    scope jsonb;
    fields jsonb;
    profile journal.write_profiles%ROWTYPE;
BEGIN
    IF expected IS DISTINCT FROM 1 OR choice IS NULL OR choice NOT IN ('approve','reject') THEN
        RETURN 'STALE';
    END IF;
    SELECT epoch INTO current_epoch FROM journal.policy_head FOR SHARE;
    SELECT r.* INTO reviewer FROM journal.reviewers r JOIN journal.proposals x USING(workspace)
      WHERE r.login=session_user AND x.handle=op FOR SHARE OF r;
    IF NOT FOUND THEN RETURN 'UNAVAILABLE'; END IF;
    SELECT * INTO p FROM journal.proposals WHERE handle=op FOR UPDATE;
    IF NOT FOUND OR EXISTS (SELECT FROM journal.decisions WHERE handle=op) THEN RETURN 'STALE'; END IF;
    at_time := clock_timestamp();
    IF reviewer.expires_at<=at_time OR p.expires_at<=at_time THEN RETURN 'EXPIRED'; END IF;
    scope:=convert_from(p.binding,'UTF8')::jsonb;
    fields:=convert_from(p.payload,'UTF8')::jsonb;
    IF current_epoch IS DISTINCT FROM 7 OR scope->>'policyEpoch' IS DISTINCT FROM current_epoch::text THEN
        RETURN 'STALE';
    END IF;
    IF choice='approve' THEN
        SELECT * INTO profile FROM journal.write_profiles WHERE verifier=scope->>'verifier' FOR SHARE;
        IF NOT FOUND OR fields IS DISTINCT FROM jsonb_build_object('ticket',profile.ticket,
             'visibility',profile.visibility,'body',profile.body)
           OR (scope @> jsonb_build_object('workspace',p.workspace,'task',p.task,'run',p.run_id,'slot',p.slot,
             'role','assistant','route','ticket.add_note','targetVersion',profile.baseline,'toolRevision','note.v1',
             'verifier',profile.verifier,'policyEpoch',current_epoch,'expiresAt',extract(epoch FROM p.expires_at)::bigint)) IS NOT TRUE
           OR coalesce(scope->>'subject','')='' THEN RETURN 'OUT_OF_SCOPE'; END IF;
        INSERT INTO journal.decisions VALUES(op,'APPROVED',session_user,reviewer.assignment,current_epoch,at_time,
          gen_random_uuid(),LEAST(at_time + interval '300 seconds',reviewer.expires_at,p.expires_at))
          ON CONFLICT DO NOTHING;
        IF FOUND THEN RETURN 'APPROVED'; END IF;
    ELSE
        INSERT INTO journal.decisions VALUES(op,'DENIED',session_user,reviewer.assignment,current_epoch,at_time,NULL,NULL)
          ON CONFLICT DO NOTHING;
        IF FOUND THEN RETURN 'DENIED'; END IF;
    END IF;
    RETURN 'STALE';
END $$;
REVOKE ALL ON FUNCTION journal.decide(uuid,integer,text) FROM PUBLIC;
GRANT USAGE ON SCHEMA journal TO ww_reviewer;
GRANT SELECT ON journal.review_cards TO ww_reviewer;
GRANT EXECUTE ON FUNCTION journal.decide(uuid,integer,text) TO ww_reviewer;
GRANT SELECT ON journal.proposal_status TO ww_gateway;
COMMIT;
