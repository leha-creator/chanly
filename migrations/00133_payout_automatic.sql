-- +goose Up
ALTER TABLE payout_review_mode ADD COLUMN release_revision bigint NOT NULL DEFAULT 0;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION protect_manual_payout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.manual = OLD.manual OR
       NEW.release_revision <> OLD.release_revision + (CASE WHEN OLD.manual THEN 1 ELSE 0 END) THEN
        RAISE EXCEPTION 'invalid payout review transition' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER protect_manual_payout ON payout_review_mode;
CREATE TRIGGER protect_manual_payout BEFORE UPDATE OF manual, release_revision ON payout_review_mode
FOR EACH ROW EXECUTE FUNCTION protect_manual_payout();
DO $$ BEGIN
    EXECUTE format('GRANT UPDATE (release_revision) ON payout_review_mode TO %I',current_setting('maxim.app_role'));
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER protect_manual_payout ON payout_review_mode;
ALTER TABLE payout_review_mode DROP COLUMN release_revision;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION protect_manual_payout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.manual OR NOT NEW.manual THEN
        RAISE EXCEPTION 'manual review cannot be released' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER protect_manual_payout BEFORE UPDATE OF manual ON payout_review_mode
FOR EACH ROW EXECUTE FUNCTION protect_manual_payout();
