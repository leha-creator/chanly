-- +goose Up
-- Keep prior immutable invitations addressable by correlation_id. Only the
-- current version participates in new commands and worker transitions.
ALTER TABLE rocketwork_onboarding ADD COLUMN superseded_at timestamptz;
ALTER TABLE rocketwork_onboarding DROP CONSTRAINT rocketwork_onboarding_pkey;
ALTER TABLE rocketwork_onboarding ADD PRIMARY KEY (correlation_id);
CREATE UNIQUE INDEX rocketwork_onboarding_current ON rocketwork_onboarding
    (environment, account_key, organization_id, action) WHERE superseded_at IS NULL;
ALTER TABLE rocketwork_onboarding ADD CONSTRAINT rocketwork_archive_invite
    CHECK (superseded_at IS NULL OR (action='invite' AND state IN ('prepared','confirmed','rejected')));

ALTER TABLE rocketwork_executor_binding ADD COLUMN phone_hash text NOT NULL DEFAULT '';
-- Backfill only contacts checked since the last profile edit.
UPDATE rocketwork_executor_binding b SET phone_hash=encode(sha256(convert_to(o.id::text || ':' || o.phone,'UTF8')),'hex')
FROM organization o WHERE b.organization_id=o.id AND b.verified_at>=o.updated_at;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM rocketwork_onboarding WHERE superseded_at IS NOT NULL) THEN
        RAISE EXCEPTION 'Cannot discard RocketWork invitation history';
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE rocketwork_executor_binding DROP COLUMN phone_hash;
DROP INDEX rocketwork_onboarding_current;
ALTER TABLE rocketwork_onboarding DROP CONSTRAINT rocketwork_onboarding_pkey;
ALTER TABLE rocketwork_onboarding ADD PRIMARY KEY (environment,account_key,organization_id,action);
ALTER TABLE rocketwork_onboarding DROP COLUMN superseded_at;
