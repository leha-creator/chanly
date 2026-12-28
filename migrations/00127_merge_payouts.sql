-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION guard_period_payout() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    b payout_period%ROWTYPE;
BEGIN
    PERFORM 1 FROM placement WHERE id=NEW.placement_id FOR UPDATE;
    SELECT h.* INTO b FROM payout_period_item i JOIN payout_period h ON h.id=i.period_id
        WHERE i.placement_id=NEW.placement_id;
    IF FOUND THEN
        IF b.closed_at IS NULL OR b.anchor_id<>NEW.placement_id OR b.organization_id<>NEW.blogger_organization_id
            OR NEW.method<>(CASE WHEN EXISTS (SELECT 1 FROM organization WHERE id=b.organization_id AND legal_type='legal_entity') THEN 'bank_transfer' ELSE 'rocketwork' END) OR NEW.idempotency_key<>'rw-period:'||NEW.id::text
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
-- +goose StatementEnd

CREATE TABLE payout_merge_archive (
    payout_id uuid PRIMARY KEY,
    placement_id uuid NOT NULL REFERENCES placement(id),
    archived_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    snapshot jsonb NOT NULL
);

-- Only first attempts that never left the manual creation queue are eligible.
CREATE VIEW mergeable_payout AS
SELECT p.id, p.placement_id, p.blogger_organization_id, p.amount, p.method, pl.status_changed_at AS accepted_at
FROM payout p JOIN placement pl ON pl.id=p.placement_id
JOIN organization org ON org.id=p.blogger_organization_id
WHERE p.status='created' AND p.attempt=1 AND p.sent_at IS NULL AND p.completed_at IS NULL
  AND p.external_id IS NULL AND p.bank_reference IS NULL AND p.receipt_url IS NULL
  AND p.idempotency_key='rw-payout:'||p.id::text
  AND pl.status='accepted' AND pl.payout_amount=p.amount AND pl.blogger_organization_id=org.id
  AND pl.status_changed_at >= date_trunc('month',now() AT TIME ZONE 'Europe/Moscow') AT TIME ZONE 'Europe/Moscow'
  AND pl.status_changed_at <= now()
  AND NOT EXISTS (SELECT FROM payout_period_item WHERE placement_id=pl.id)
  AND NOT EXISTS (SELECT FROM payout_schedule_exclusion WHERE placement_id=pl.id AND separate)
  AND NOT EXISTS (SELECT FROM payout_step_approval WHERE payout_id=p.id)
  AND NOT EXISTS (SELECT FROM ledger_transaction WHERE payout_id=p.id)
  AND NOT EXISTS (SELECT FROM admin_approval WHERE kind='payout_mark_paid' AND payload->>'payout_id'=p.id::text)
  AND ((p.method='bank_transfer' AND org.legal_type='legal_entity')
    OR (p.method='rocketwork' AND org.legal_type<>'legal_entity'
      AND EXISTS (SELECT FROM payout_review_mode WHERE payout_id=p.id AND manual)
      AND EXISTS (SELECT FROM rocketwork_workflow WHERE payout_id=p.id AND phase='prepared' AND task_id IS NULL)
      AND EXISTS (SELECT FROM rocketwork_operation WHERE payout_id=p.id AND action='create' AND state='prepared')
      AND NOT EXISTS (SELECT FROM rocketwork_operation WHERE payout_id=p.id AND (action<>'create' OR state<>'prepared'))));

-- +goose StatementBegin
CREATE FUNCTION archive_unsubmitted_payout(target uuid) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public,pg_temp AS $$
BEGIN
    PERFORM 1 FROM payout WHERE id=target FOR UPDATE;
    PERFORM 1 FROM rocketwork_workflow WHERE payout_id=target FOR UPDATE;
    PERFORM 1 FROM rocketwork_operation WHERE payout_id=target FOR UPDATE;
    IF NOT EXISTS (SELECT FROM mergeable_payout WHERE id=target) THEN RETURN false; END IF;
    INSERT INTO payout_merge_archive(payout_id,placement_id,snapshot)
    SELECT p.id,p.placement_id,jsonb_build_object('payout',p,'review',m,'workflow',w,'operation',op)
    FROM payout p LEFT JOIN payout_review_mode m ON m.payout_id=p.id
    LEFT JOIN rocketwork_workflow w ON w.payout_id=p.id
    LEFT JOIN rocketwork_operation op ON op.payout_id=p.id WHERE p.id=target;
    DELETE FROM rocketwork_operation WHERE payout_id=target;
    DELETE FROM rocketwork_workflow WHERE payout_id=target;
    DELETE FROM payout WHERE id=target;
    RETURN true;
END $$;
-- +goose StatementEnd

-- No archive can commit without its replacement accrual.
-- +goose StatementBegin
CREATE FUNCTION verify_merged_accrual() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog,public,pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM payout_period_item i JOIN payout_period h ON h.id=i.period_id
        WHERE i.placement_id=NEW.placement_id AND h.closed_at IS NULL AND h.ends_at>clock_timestamp()
        AND i.amount=(NEW.snapshot->'payout'->>'amount')::bigint) THEN
        RAISE EXCEPTION 'missing replacement accrual';
    END IF;
    -- An explicitly reviewed payout must stay manual even in an automatic pilot.
    UPDATE payout_period h SET allow_automatic=false FROM payout_period_item i
      WHERE i.placement_id=NEW.placement_id AND i.period_id=h.id AND h.allow_automatic;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER verify_merged_accrual AFTER INSERT ON payout_merge_archive
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION verify_merged_accrual();
REVOKE ALL ON FUNCTION verify_merged_accrual() FROM PUBLIC;
REVOKE ALL ON FUNCTION archive_unsubmitted_payout(uuid) FROM PUBLIC;
-- +goose StatementBegin
DO $$ DECLARE app_role text := current_setting('maxim.app_role'); BEGIN
    EXECUTE format('REVOKE ALL ON payout_merge_archive FROM %I',app_role);
    EXECUTE format('GRANT SELECT ON mergeable_payout TO %I',app_role);
    EXECUTE format('GRANT EXECUTE ON FUNCTION archive_unsubmitted_payout(uuid) TO %I',app_role);
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT FROM payout_merge_archive) OR EXISTS (
        SELECT FROM payout_period h JOIN organization o ON o.id=h.organization_id WHERE o.legal_type='legal_entity'
    ) THEN RAISE EXCEPTION 'cannot discard payout history'; END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION archive_unsubmitted_payout(uuid);
DROP VIEW mergeable_payout;
DROP TABLE payout_merge_archive;
DROP FUNCTION verify_merged_accrual();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION guard_period_payout() RETURNS trigger LANGUAGE plpgsql AS $$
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
-- +goose StatementEnd
