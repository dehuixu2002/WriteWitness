BEGIN;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA target;
CREATE SCHEMA lab_api;

-- The trusted harness selects a single active operation for this isolated lab.
-- Neither tool callers nor the observer can change the run or mask.
CREATE TABLE target.active_scope (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    run_id uuid NOT NULL,
    operation_id text NOT NULL CHECK (operation_id <> ''),
    mask_visibility boolean NOT NULL
);
CREATE TABLE target.changes (
    change_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id uuid NOT NULL,
    operation_id text NOT NULL,
    kind text NOT NULL,
    ticket text NOT NULL,
    visibility text CHECK (visibility IN ('internal', 'public')),
    body text
);
CREATE INDEX changes_by_operation ON target.changes (run_id, operation_id, change_id);

-- An updatable view limits inserts to the current run. The service may create
-- duplicate effects, which the verifier must be able to observe.
CREATE VIEW lab_api.append_change AS
SELECT run_id, operation_id, kind, ticket, visibility, body
FROM target.changes
WHERE run_id = (SELECT run_id FROM target.active_scope)
WITH LOCAL CHECK OPTION;

CREATE VIEW lab_api.observed_changes WITH (security_barrier = true) AS
SELECT c.change_id, c.run_id, c.operation_id, c.kind, c.ticket,
       CASE WHEN s.mask_visibility THEN NULL ELSE c.visibility END AS visibility,
       c.body
FROM target.changes AS c
JOIN target.active_scope AS s USING (run_id, operation_id);

GRANT USAGE ON SCHEMA lab_api TO ww_fixture, ww_observer;
GRANT INSERT ON lab_api.append_change TO ww_fixture;
GRANT SELECT ON lab_api.observed_changes TO ww_observer;
GRANT USAGE ON SCHEMA target TO ww_grader;
GRANT SELECT ON target.changes TO ww_grader;
COMMIT;
