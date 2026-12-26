-- +goose Up
-- The first attempt receives the period UUID. The existing placement FK is
-- the registry anchor only. Membership and amounts live in payout_period_item.
CREATE TABLE payout_period (
    id uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organization(id),
    anchor_id uuid NOT NULL UNIQUE REFERENCES placement(id),
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    allow_automatic boolean NOT NULL DEFAULT false,
    closed_at timestamptz CHECK (closed_at >= ends_at),
    UNIQUE (organization_id, starts_at),
    CHECK (starts_at = date_trunc('month', starts_at AT TIME ZONE 'Europe/Moscow') AT TIME ZONE 'Europe/Moscow'),
    CHECK (ends_at = ((starts_at AT TIME ZONE 'Europe/Moscow') + interval '1 month') AT TIME ZONE 'Europe/Moscow')
);

CREATE TABLE payout_period_item (
    placement_id uuid PRIMARY KEY REFERENCES placement(id),
    period_id uuid NOT NULL REFERENCES payout_period(id),
    amount bigint NOT NULL CHECK (amount > 0),
    accepted_at timestamptz NOT NULL,
    facts jsonb NOT NULL CHECK (jsonb_typeof(facts)='object')
);
CREATE INDEX payout_period_item_order ON payout_period_item(period_id, accepted_at, placement_id);

-- +goose StatementBegin
CREATE FUNCTION guard_payout_period_item() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    b payout_period%ROWTYPE;
BEGIN
    PERFORM 1 FROM placement WHERE id=NEW.placement_id FOR UPDATE;
    SELECT * INTO STRICT b FROM payout_period WHERE id=NEW.period_id FOR UPDATE;
    IF b.closed_at IS NOT NULL OR NEW.accepted_at < b.starts_at OR NEW.accepted_at >= b.ends_at
       OR EXISTS (SELECT 1 FROM payout WHERE placement_id=NEW.placement_id)
       OR NOT EXISTS (SELECT 1 FROM placement WHERE id=NEW.placement_id AND status='accepted'
            AND blogger_organization_id=b.organization_id AND payout_amount=NEW.amount) THEN
        RAISE EXCEPTION 'invalid payout period item' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER guard_payout_period_item BEFORE INSERT ON payout_period_item
FOR EACH ROW EXECUTE FUNCTION guard_payout_period_item();
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION guard_period_payout() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    b payout_period%ROWTYPE;
BEGIN
    PERFORM 1 FROM placement WHERE id=NEW.placement_id FOR UPDATE;
    SELECT h.* INTO b FROM payout_period_item i JOIN payout_period h ON h.id=i.period_id
        WHERE i.placement_id=NEW.placement_id;
    IF FOUND THEN
        IF b.closed_at IS NULL OR b.anchor_id<>NEW.placement_id OR b.organization_id<>NEW.blogger_organization_id
            OR NEW.method<>'rocketwork' OR NEW.idempotency_key<>'rw-period:'||NEW.id::text
            OR (NEW.attempt=1 AND NEW.id<>b.id)
            OR (NEW.attempt>1 AND NOT EXISTS (SELECT 1 FROM payout p WHERE p.id=b.id))
            OR NEW.amount IS DISTINCT FROM (SELECT sum(amount) FROM payout_period_item WHERE period_id=b.id) THEN
            RAISE EXCEPTION 'placement reserved for period payout' USING ERRCODE='23514';
        END IF;
    ELSIF NEW.idempotency_key LIKE 'rw-period:%' THEN
        RAISE EXCEPTION 'missing payout period' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER guard_period_payout BEFORE INSERT ON payout
FOR EACH ROW EXECUTE FUNCTION guard_period_payout();
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    app_role text := current_setting('maxim.app_role');
BEGIN
    EXECUTE format('REVOKE DELETE, TRUNCATE, UPDATE ON payout_period_item, payout_period FROM %I', app_role);
    EXECUTE format('GRANT UPDATE(closed_at) ON payout_period TO %I', app_role);
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM payout_period) THEN
        RAISE EXCEPTION 'cannot discard reserved or settled period payouts';
    END IF;
END $$;
-- +goose StatementEnd
DROP TRIGGER guard_period_payout ON payout;
DROP FUNCTION guard_period_payout();
DROP TRIGGER guard_payout_period_item ON payout_period_item;
DROP FUNCTION guard_payout_period_item();
DROP TABLE payout_period_item;
DROP TABLE payout_period;
