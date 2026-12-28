-- +goose Up
-- Existing jobs and windows retain their original planned cutoff.
CREATE EXTENSION IF NOT EXISTS btree_gist;
ALTER TABLE payout_period DROP CONSTRAINT payout_period_starts_at_check,
 DROP CONSTRAINT payout_period_check1,
 ADD COLUMN planned_end timestamptz,
 ADD COLUMN early_confirmation text;
UPDATE payout_period SET planned_end=ends_at;
ALTER TABLE payout_period ALTER COLUMN planned_end SET NOT NULL,
 ADD CONSTRAINT payout_window CHECK(starts_at < ends_at AND ends_at <= planned_end AND (closed_at IS NOT NULL OR ends_at=planned_end)),
 ADD CONSTRAINT payout_no_overlap EXCLUDE USING gist (organization_id WITH =, tstzrange(starts_at,ends_at,'[)') WITH &&);
ALTER TABLE payout_schedule_default ADD COLUMN calendar text NOT NULL DEFAULT 'monthly',
 ADD COLUMN previous_calendar text, ADD COLUMN transition_at timestamptz;
ALTER TABLE payout_schedule_org ADD COLUMN calendar text NOT NULL DEFAULT 'monthly',
 ADD COLUMN previous_calendar text, ADD COLUMN transition_at timestamptz;
-- +goose StatementBegin
DO $$ BEGIN
 EXECUTE format('GRANT UPDATE(ends_at,allow_automatic,early_confirmation) ON payout_period TO %I',current_setting('maxim.app_role'));
END $$;
-- +goose StatementEnd

CREATE OR REPLACE VIEW mergeable_payout AS
SELECT p.id, p.placement_id, p.blogger_organization_id, p.amount, p.method, pl.status_changed_at AS accepted_at
FROM payout p JOIN placement pl ON pl.id=p.placement_id
JOIN organization org ON org.id=p.blogger_organization_id
WHERE p.status='created' AND p.attempt=1 AND p.sent_at IS NULL AND p.completed_at IS NULL
  AND p.external_id IS NULL AND p.bank_reference IS NULL AND p.receipt_url IS NULL
  AND p.idempotency_key='rw-payout:'||p.id::text
  AND pl.status='accepted' AND pl.payout_amount=p.amount AND pl.blogger_organization_id=org.id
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
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT FROM payout_period WHERE starts_at <> date_trunc('month',starts_at AT TIME ZONE 'Europe/Moscow') AT TIME ZONE 'Europe/Moscow'
 OR ends_at <> ((starts_at AT TIME ZONE 'Europe/Moscow') + interval '1 month') AT TIME ZONE 'Europe/Moscow')
 OR EXISTS(SELECT FROM payout_schedule_default WHERE calendar<>'monthly')
 OR EXISTS(SELECT FROM payout_schedule_org WHERE calendar<>'monthly') THEN RAISE EXCEPTION 'flexible payout periods in use'; END IF;
 EXECUTE format('REVOKE UPDATE(ends_at,allow_automatic,early_confirmation) ON payout_period FROM %I',current_setting('maxim.app_role'));
END $$;
-- +goose StatementEnd
CREATE OR REPLACE VIEW mergeable_payout AS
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
ALTER TABLE payout_schedule_org DROP COLUMN calendar, DROP COLUMN previous_calendar, DROP COLUMN transition_at;
ALTER TABLE payout_schedule_default DROP COLUMN calendar, DROP COLUMN previous_calendar, DROP COLUMN transition_at;
ALTER TABLE payout_period DROP CONSTRAINT payout_no_overlap, DROP CONSTRAINT payout_window, DROP COLUMN planned_end,DROP COLUMN early_confirmation,
 ADD CHECK (starts_at = date_trunc('month', starts_at AT TIME ZONE 'Europe/Moscow') AT TIME ZONE 'Europe/Moscow'),
 ADD CHECK (ends_at = ((starts_at AT TIME ZONE 'Europe/Moscow') + interval '1 month') AT TIME ZONE 'Europe/Moscow');
