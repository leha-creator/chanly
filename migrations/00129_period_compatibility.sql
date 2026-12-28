-- +goose Up
-- The blue slot can still open a monthly period after migration, before
-- the green API starts. Never move the original cutoff on a later update.
-- +goose StatementBegin
CREATE FUNCTION initialize_planned_end() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.planned_end := NEW.ends_at;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER initialize_planned_end BEFORE INSERT ON payout_period
    FOR EACH ROW WHEN (NEW.planned_end IS NULL)
    EXECUTE FUNCTION initialize_planned_end();

-- +goose Down
DROP TRIGGER initialize_planned_end ON payout_period;
DROP FUNCTION initialize_planned_end();
