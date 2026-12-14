-- +goose Up
ALTER TABLE rocketwork_operation ADD COLUMN diagnostic text NOT NULL DEFAULT ''
    CHECK (char_length(diagnostic)<=2000);

-- +goose StatementBegin
CREATE FUNCTION protect_manual_payout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.manual OR NOT NEW.manual THEN
        RAISE EXCEPTION 'manual review cannot be released' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER protect_manual_payout BEFORE UPDATE OF manual ON payout_review_mode
FOR EACH ROW EXECUTE FUNCTION protect_manual_payout();
DO $$ DECLARE app_role text := current_setting('maxim.app_role'); BEGIN
    EXECUTE format('GRANT UPDATE (manual) ON payout_review_mode TO %I',app_role);
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ DECLARE app_role text := current_setting('maxim.app_role'); BEGIN
    EXECUTE format('REVOKE UPDATE (manual) ON payout_review_mode FROM %I',app_role);
END $$;
-- +goose StatementEnd
DROP TRIGGER protect_manual_payout ON payout_review_mode;
DROP FUNCTION protect_manual_payout();
ALTER TABLE rocketwork_operation DROP COLUMN diagnostic;
