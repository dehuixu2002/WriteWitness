BEGIN;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA journal;
CREATE TABLE journal.operations (
    run_id uuid NOT NULL,
    operation_id text NOT NULL CHECK (operation_id <> ''),
    revision bigint NOT NULL DEFAULT 0 CHECK (revision >= 0),
    PRIMARY KEY (run_id, operation_id)
);
GRANT USAGE ON SCHEMA journal TO ww_gateway;
GRANT SELECT, INSERT ON journal.operations TO ww_gateway;
-- An identity is bound to its first proposal. Keep its private snapshot off the wire.
CREATE TABLE journal.proposals (
    workspace text NOT NULL,
    run_id text NOT NULL,
    task text NOT NULL,
    slot text NOT NULL,
    handle uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    binding bytea NOT NULL CHECK (octet_length(binding) BETWEEN 1 AND 4096),
    payload bytea NOT NULL CHECK (octet_length(payload) BETWEEN 1 AND 4096),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (workspace, run_id, task, slot)
);
GRANT SELECT ON journal.proposals TO ww_gateway;
GRANT INSERT (workspace, run_id, task, slot, binding, payload, expires_at)
    ON journal.proposals TO ww_gateway;
-- State transitions and the atomic event cursor belong to WW-07.
COMMIT;
