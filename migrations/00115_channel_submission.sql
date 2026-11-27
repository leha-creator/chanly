-- +goose Up
ALTER TABLE channel DROP CONSTRAINT channel_status_check,
    DROP CONSTRAINT channel_status_before_disconnect_check,
    ADD CONSTRAINT channel_status_check CHECK (status IN
        ('unclaimed','pending_rights','draft','moderation','active','rejected','suspended','disconnected','blocked')),
    ADD CONSTRAINT channel_status_before_disconnect_check CHECK (status_before_disconnect IN
        ('unclaimed','pending_rights','draft','moderation','active','rejected','suspended','blocked'));

-- Keep complete legacy submissions in the queue. The old connection flow also
-- put unfinished profiles there without a submission by their owner.
WITH policy AS (
    SELECT coalesce(nullif(current_setting('maxim.channel_min_price', true), '')::bigint, 10000) AS minimum,
           coalesce(nullif(current_setting('maxim.channel_rkn_threshold', true), '')::integer, 10000) AS threshold
)
UPDATE channel c SET
    status = CASE WHEN c.organization_id IS NULL THEN 'unclaimed'
                  WHEN NOT c.bot_is_admin OR NOT (c.bot_permissions @> ARRAY['write','delete']) THEN 'pending_rights'
                  ELSE 'draft' END,
    status_reason = CASE WHEN c.organization_id IS NOT NULL
                         AND (NOT c.bot_is_admin OR NOT (c.bot_permissions @> ARRAY['write','delete']))
                         THEN 'missing_rights' END,
    unclaimed_since = CASE WHEN c.organization_id IS NULL THEN coalesce(c.unclaimed_since, now()) ELSE c.unclaimed_since END,
    updated_at = now(), lock_version = c.lock_version + 1
FROM policy WHERE c.status = 'moderation' AND (
    c.organization_id IS NULL OR NOT c.bot_is_admin OR NOT (c.bot_permissions @> ARRAY['write','delete'])
    OR char_length(c.description) > 2000 OR char_length(c.rkn_number) > 50
    OR (c.subscribers_count > policy.threshold AND (c.rkn_status = 'rejected'
        OR coalesce(c.rkn_number, '') !~ '[^[:space:]\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\u0085]'))
    OR NOT EXISTS (SELECT 1 FROM channel_category cat WHERE cat.id = c.category_id AND cat.is_active)
    OR NOT coalesce((SELECT bool_and(p.amount BETWEEN policy.minimum AND 1000000000)
                     FROM channel_price p JOIN placement_format f ON f.id = p.format_id
                     WHERE p.channel_id = c.id AND p.is_enabled AND f.is_active), false)
);

-- Archiving a directory entry can invalidate a previously complete submission.
-- Lock affected channels in the same order for concurrent format changes.
-- +goose StatementBegin
CREATE FUNCTION channel_category_withdraw_submission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE channel SET status = 'draft', status_reason = NULL, updated_at = now(), lock_version = lock_version + 1
    WHERE status = 'moderation' AND category_id = NEW.id;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER channel_category_withdraw_submission AFTER UPDATE OF is_active ON channel_category
    FOR EACH ROW WHEN (OLD.is_active AND NOT NEW.is_active) EXECUTE FUNCTION channel_category_withdraw_submission();

-- +goose StatementBegin
CREATE FUNCTION channel_format_withdraw_submission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM c.id FROM channel c JOIN channel_price p ON p.channel_id = c.id
      WHERE c.status = 'moderation' AND p.format_id = NEW.id AND p.is_enabled
      ORDER BY c.id FOR UPDATE OF c;
    UPDATE channel c SET status = 'draft', status_reason = NULL, updated_at = now(), lock_version = lock_version + 1
      WHERE c.status = 'moderation' AND EXISTS (
          SELECT 1 FROM channel_price p WHERE p.channel_id = c.id AND p.format_id = NEW.id AND p.is_enabled)
        AND NOT coalesce((
          SELECT bool_and(p.amount BETWEEN TG_ARGV[0]::bigint AND 1000000000)
          FROM channel_price p JOIN placement_format f ON f.id = p.format_id
          WHERE p.channel_id = c.id AND p.is_enabled AND f.is_active), false);
    RETURN NULL;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE
    minimum bigint := coalesce(nullif(current_setting('maxim.channel_min_price', true), '')::bigint, 10000);
BEGIN
    EXECUTE format('CREATE TRIGGER channel_format_withdraw_submission AFTER UPDATE OF is_active ON placement_format
        FOR EACH ROW WHEN (OLD.is_active AND NOT NEW.is_active) EXECUTE FUNCTION channel_format_withdraw_submission(%L)', minimum);
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER channel_format_withdraw_submission ON placement_format;
DROP FUNCTION channel_format_withdraw_submission();
DROP TRIGGER channel_category_withdraw_submission ON channel_category;
DROP FUNCTION channel_category_withdraw_submission();

UPDATE channel SET status = 'pending_rights', status_reason = NULL, updated_at = now(), lock_version = lock_version + 1
WHERE status = 'draft';
UPDATE channel SET status_before_disconnect = 'pending_rights' WHERE status_before_disconnect = 'draft';
SET CONSTRAINTS ALL IMMEDIATE;
ALTER TABLE channel DROP CONSTRAINT channel_status_check,
    DROP CONSTRAINT channel_status_before_disconnect_check,
    ADD CONSTRAINT channel_status_check CHECK (status IN
        ('unclaimed','pending_rights','moderation','active','rejected','suspended','disconnected','blocked')),
    ADD CONSTRAINT channel_status_before_disconnect_check CHECK (status_before_disconnect IN
        ('unclaimed','pending_rights','moderation','active','rejected','suspended','blocked'));
