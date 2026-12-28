BEGIN;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA target;
CREATE SCHEMA lab_api;

-- The trusted harness selects a single active operation for this isolated lab.
-- Neither tool callers nor the observer can change the run or mask.
CREATE TABLE target.active_scope (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    run_id uuid NOT NULL,
    operation_id text NOT NULL CHECK (octet_length(operation_id) BETWEEN 1 AND 128),
    baseline_version integer NOT NULL DEFAULT 7 CHECK (baseline_version>0),
    sealed boolean NOT NULL DEFAULT false,
    record_count bigint NOT NULL DEFAULT 0,
    mask_visibility boolean NOT NULL,
    mask_attribution boolean NOT NULL DEFAULT false
);
CREATE TABLE target.changes (
    change_id bigint NOT NULL,
    run_id uuid NOT NULL,
    operation_id text NOT NULL,
    source text NOT NULL DEFAULT 'operation' CHECK (source IN ('operation', 'background')),
    kind text NOT NULL CHECK (octet_length(kind) BETWEEN 1 AND 64),
    ticket text NOT NULL CHECK (octet_length(ticket) BETWEEN 1 AND 128),
    visibility text CHECK (visibility IN ('internal', 'public')),
    body text CHECK (octet_length(body) <= 1024),
    PRIMARY KEY (run_id, change_id)
);
CREATE INDEX changes_by_operation ON target.changes (run_id, operation_id, change_id);

-- The launcher cannot choose a prior run ID or reopen an existing window.
CREATE FUNCTION lab_api.start_attributed_window(op text, masked boolean, mask_attr boolean, expected_version integer DEFAULT 7)
RETURNS uuid LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog, pg_temp AS $$
DECLARE
    fresh uuid := gen_random_uuid();
BEGIN
    INSERT INTO target.active_scope(run_id, operation_id, mask_visibility, mask_attribution, baseline_version)
    VALUES (fresh, op, masked, mask_attr, expected_version)
    ON CONFLICT (singleton) DO UPDATE SET
        run_id=fresh, operation_id=op, mask_visibility=masked, mask_attribution=mask_attr,
        baseline_version=expected_version, sealed=false, record_count=0;
    RETURN fresh;
END $$;

CREATE FUNCTION lab_api.start_window(op text, masked boolean, expected_version integer DEFAULT 7)
RETURNS uuid LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog, pg_temp AS $$
BEGIN
    RETURN lab_api.start_attributed_window(op, masked, false, expected_version);
END $$;

-- Stamp each distinct mutation under the same row lock used by the seal.
-- If an insert rolls back, so does its counter increment.
CREATE FUNCTION target.stamp_change()
RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog, pg_temp AS $$
BEGIN
    IF NEW.source = 'background' THEN
        UPDATE target.active_scope SET record_count=record_count+1
            WHERE run_id=NEW.run_id AND NOT sealed
            RETURNING record_count INTO NEW.change_id;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'inactive or closed target window' USING ERRCODE='44000';
        END IF;
        NEW.operation_id := 'bg:' || NEW.run_id::text || ':' || NEW.change_id::text;
    ELSIF NEW.source = 'operation' THEN
        UPDATE target.active_scope SET record_count=record_count+1
            WHERE run_id=NEW.run_id AND operation_id=NEW.operation_id AND NOT sealed
            RETURNING record_count INTO NEW.change_id;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'inactive or closed target window' USING ERRCODE='44000';
        END IF;
    ELSE
        RAISE EXCEPTION 'invalid change source' USING ERRCODE='44000';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER guard_change BEFORE INSERT ON target.changes
    FOR EACH ROW EXECUTE FUNCTION target.stamp_change();

-- Only the dedicated background role may record unrelated target activity.
-- Provenance and the synthetic background operation ID are assigned here.
CREATE FUNCTION lab_api.append_background_change(
    run uuid, change_kind text, change_ticket text, change_visibility text, change_body text
)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog, pg_temp AS $$
BEGIN
    INSERT INTO target.changes(run_id, operation_id, kind, ticket, visibility, body, source)
    VALUES (run, 'bg', change_kind, change_ticket, change_visibility, change_body, 'background');
END $$;

CREATE FUNCTION lab_api.seal_window(run uuid, op text)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog, pg_temp AS $$
BEGIN
    UPDATE target.active_scope SET sealed=true
        WHERE run_id=run AND operation_id=op AND NOT sealed;
    RETURN FOUND;
END $$;
REVOKE ALL ON FUNCTION lab_api.start_window(text,boolean,integer),
    lab_api.start_attributed_window(text,boolean,boolean,integer),
    lab_api.append_background_change(uuid,text,text,text,text),
    lab_api.seal_window(uuid,text),
    target.stamp_change() FROM PUBLIC;
GRANT USAGE ON SCHEMA lab_api TO ww_controller, ww_background;
GRANT EXECUTE ON FUNCTION lab_api.start_window(text,boolean,integer),
    lab_api.start_attributed_window(text,boolean,boolean,integer) TO ww_controller;
GRANT EXECUTE ON FUNCTION lab_api.append_background_change(uuid,text,text,text,text) TO ww_background;
GRANT EXECUTE ON FUNCTION lab_api.seal_window(uuid,text) TO ww_fixture;

CREATE VIEW lab_api.observed_window WITH (security_barrier=true) AS
SELECT run_id, operation_id, baseline_version, sealed, record_count FROM target.active_scope;

-- An updatable view limits inserts to the current run and operation source.
-- Duplicate effects remain allowed so the verifier can observe them.
CREATE VIEW lab_api.append_change AS
SELECT run_id, operation_id, kind, ticket, visibility, body
FROM target.changes
WHERE run_id = (SELECT run_id FROM target.active_scope) AND source = 'operation'
WITH LOCAL CHECK OPTION;

-- Join by run_id so background and masked-attribution rows remain visible.
-- Hide operation_id on background rows and null both provenance columns when masked.
CREATE VIEW lab_api.observed_changes WITH (security_barrier = true) AS
SELECT c.change_id, c.run_id,
       CASE WHEN s.mask_attribution OR c.source = 'background' THEN NULL ELSE c.operation_id END AS operation_id,
       CASE WHEN s.mask_attribution THEN NULL ELSE c.source END AS source,
       c.kind, c.ticket,
       CASE WHEN s.mask_visibility THEN NULL ELSE c.visibility END AS visibility,
       c.body
FROM target.changes AS c
JOIN target.active_scope AS s ON c.run_id = s.run_id;

GRANT USAGE ON SCHEMA lab_api TO ww_fixture, ww_observer;
GRANT INSERT ON lab_api.append_change TO ww_fixture;
GRANT SELECT ON lab_api.observed_changes, lab_api.observed_window TO ww_observer;
GRANT USAGE ON SCHEMA target TO ww_grader;
GRANT SELECT ON target.changes TO ww_grader;
COMMIT;
