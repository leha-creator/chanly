-- +goose Up
CREATE TABLE payout_review_default (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    manual boolean NOT NULL,
    revision bigint NOT NULL DEFAULT 1
);
INSERT INTO payout_review_default(manual) VALUES (true);

CREATE TABLE payout_review_mode (
    payout_id uuid PRIMARY KEY REFERENCES payout(id) ON DELETE CASCADE,
    manual boolean NOT NULL
);
-- Preserve the prior automatic flow. Create-only tasks always require explicit steps.
INSERT INTO payout_review_mode
SELECT p.id, coalesce((w.terms->>'create_only_until')::bigint,0) <> 0
FROM payout p LEFT JOIN rocketwork_workflow w ON w.payout_id=p.id WHERE p.method='rocketwork';

-- +goose StatementBegin
CREATE FUNCTION capture_payout_review_mode() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO payout_review_mode(payout_id,manual)
    VALUES (NEW.id, (SELECT manual FROM payout_review_default WHERE singleton FOR SHARE));
    RETURN NEW;
END $$;
CREATE TRIGGER capture_payout_review AFTER INSERT ON payout
FOR EACH ROW WHEN (NEW.method='rocketwork') EXECUTE FUNCTION capture_payout_review_mode();
-- +goose StatementEnd

CREATE TABLE payout_step_approval (
    payout_id uuid NOT NULL REFERENCES rocketwork_workflow(payout_id),
    action text NOT NULL CHECK (action IN ('create','complete','sign_act','pay')),
    task_id bigint NOT NULL,
    provider_status text NOT NULL,
    commission bigint NOT NULL CHECK (commission >= 0),
    admin_id uuid NOT NULL,
    approved_at timestamptz NOT NULL,
    PRIMARY KEY (payout_id,action)
);
-- +goose StatementBegin
DO $$ DECLARE app_role text := current_setting('maxim.app_role'); BEGIN
    EXECUTE format('REVOKE UPDATE, DELETE, TRUNCATE ON payout_step_approval, payout_review_mode FROM %I',app_role);
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER capture_payout_review ON payout;
DROP FUNCTION capture_payout_review_mode();
DROP TABLE payout_step_approval, payout_review_mode, payout_review_default;
