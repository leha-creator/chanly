-- +goose Up
-- One revision serializes admin decisions, including changes to the inherited
-- setting while a confirmation dialog for an exception is open.
CREATE TABLE payout_schedule_default (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    monthly boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0)
);
INSERT INTO payout_schedule_default (monthly) VALUES (false);

CREATE TABLE payout_schedule_org (
    organization_id uuid PRIMARY KEY REFERENCES blogger_profile(organization_id),
    monthly boolean
);
CREATE TABLE payout_schedule_exclusion (
    placement_id uuid PRIMARY KEY REFERENCES placement(id),
    separate boolean NOT NULL
);

-- The app role cannot directly edit period membership. A split is possible
-- only before the cutoff, with both the placement and header locked in this
-- order. The caller inserts an individual payout and its review in the same tx.
-- +goose StatementBegin
CREATE FUNCTION detach_open_payout_item(batch uuid, line uuid)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog, public, pg_temp AS $$
DECLARE
    replacement uuid;
BEGIN
    PERFORM 1 FROM placement WHERE id=line AND status='accepted' FOR UPDATE;
    IF NOT FOUND THEN RETURN false; END IF;
    PERFORM 1 FROM payout_period WHERE id=batch FOR UPDATE;
    IF NOT FOUND OR NOT EXISTS (
        SELECT 1 FROM payout_period WHERE id=batch AND closed_at IS NULL AND ends_at > clock_timestamp()
    ) OR EXISTS (SELECT 1 FROM payout WHERE placement_id=line OR id=batch) THEN
        RETURN false;
    END IF;
    DELETE FROM payout_period_item WHERE placement_id=line AND period_id=batch;
    IF NOT FOUND THEN RETURN false; END IF;
    SELECT placement_id INTO replacement FROM payout_period_item
      WHERE period_id=batch ORDER BY accepted_at,placement_id LIMIT 1;
    IF replacement IS NULL THEN
        -- A later placement can open a fresh period with its own dedupe key.
        DELETE FROM payout_period WHERE id=batch;
    ELSE
        UPDATE payout_period SET anchor_id=replacement WHERE id=batch AND anchor_id=line;
    END IF;
    RETURN true;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION detach_open_payout_item(uuid,uuid) FROM PUBLIC;
-- +goose StatementBegin
DO $$
DECLARE
    app_role text := current_setting('maxim.app_role');
BEGIN
    EXECUTE format('GRANT EXECUTE ON FUNCTION detach_open_payout_item(uuid,uuid) TO %I', app_role);
    EXECUTE format('REVOKE DELETE, TRUNCATE, INSERT ON payout_schedule_default FROM %I', app_role);
    EXECUTE format('REVOKE DELETE, TRUNCATE ON payout_schedule_org, payout_schedule_exclusion FROM %I', app_role);
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM payout_schedule_default WHERE revision>1) THEN
        RAISE EXCEPTION 'payout schedule has been configured';
    END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION detach_open_payout_item(uuid,uuid);
DROP TABLE payout_schedule_exclusion, payout_schedule_org, payout_schedule_default;
