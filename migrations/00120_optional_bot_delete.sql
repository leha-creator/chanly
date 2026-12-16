-- +goose Up
-- release: expand
ALTER TABLE channel DROP CONSTRAINT channel_active_requirements;
ALTER TABLE channel ADD CONSTRAINT channel_active_requirements CHECK (status <> 'active' OR (
    organization_id IS NOT NULL AND category_id IS NOT NULL
    AND bot_is_admin AND bot_permissions @> ARRAY['write']));

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION channel_store_profile_status() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    legacy boolean := current_setting('maxim.channel_submission', true) IS DISTINCT FROM 'explicit';
    valid_prices boolean;
BEGIN
    IF NEW.status_before_disconnect IS DISTINCT FROM 'pending_rights' THEN
        NEW.draft_before_disconnect := NEW.status_before_disconnect IS NOT DISTINCT FROM 'draft';
        IF NEW.draft_before_disconnect THEN NEW.status_before_disconnect := 'pending_rights'; END IF;
    ELSIF TG_OP = 'UPDATE' AND OLD.profile_draft AND NEW.status = 'disconnected' THEN
        NEW.draft_before_disconnect := true;
    END IF;

    IF NEW.status = 'draft' THEN
        NEW.status := 'pending_rights';
        NEW.profile_draft := true;
    ELSIF legacy AND (NEW.status = 'moderation' OR
            (TG_OP = 'UPDATE' AND OLD.profile_draft AND NEW.status = 'pending_rights')) THEN
        -- A legacy writer has no submit flag. Preserve its implied submission
        -- only if the resultant profile satisfies the new queue requirements.
        -- Reference locks serialize this check with category/format withdrawal.
        NEW.profile_draft := false;
        IF NEW.organization_id IS NULL THEN
            NEW.status := 'unclaimed';
            NEW.unclaimed_since := coalesce(NEW.unclaimed_since, now());
        ELSIF NOT NEW.bot_is_admin OR NOT (NEW.bot_permissions @> ARRAY['write']) THEN
            NEW.status := 'pending_rights';
            NEW.status_reason := 'missing_rights';
        ELSE
            PERFORM id FROM channel_category WHERE id=NEW.category_id AND is_active FOR SHARE;
            IF FOUND AND coalesce(char_length(NEW.description), 0) <= 2000
                AND coalesce(char_length(NEW.rkn_number), 0) <= 50 AND
                (NEW.subscribers_count <= TG_ARGV[0]::integer OR
                 (NEW.rkn_status <> 'rejected' AND coalesce(NEW.rkn_number, '') ~ '[^[:space:]\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\u0085]')) THEN
                SELECT bool_and(offers.amount BETWEEN TG_ARGV[1]::bigint AND 1000000000)
                INTO valid_prices FROM (
                    SELECT p.amount FROM channel_price p JOIN placement_format f ON f.id=p.format_id
                    WHERE p.channel_id=NEW.id AND p.is_enabled AND f.is_active
                    ORDER BY f.position, f.id FOR SHARE OF f
                ) offers;
            END IF;
            NEW.profile_draft := NOT coalesce(valid_prices, false);
            NEW.status := CASE WHEN NEW.profile_draft THEN 'pending_rights' ELSE 'moderation' END;
            NEW.status_reason := NULL;
        END IF;
    ELSE
        NEW.profile_draft := false;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

-- +goose Down
ALTER TABLE channel DROP CONSTRAINT channel_active_requirements;
ALTER TABLE channel ADD CONSTRAINT channel_active_requirements CHECK (status <> 'active' OR (
    organization_id IS NOT NULL AND category_id IS NOT NULL
    AND bot_permissions @> ARRAY['write','delete']));

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION channel_store_profile_status() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    legacy boolean := current_setting('maxim.channel_submission', true) IS DISTINCT FROM 'explicit';
    valid_prices boolean;
BEGIN
    IF NEW.status_before_disconnect IS DISTINCT FROM 'pending_rights' THEN
        NEW.draft_before_disconnect := NEW.status_before_disconnect IS NOT DISTINCT FROM 'draft';
        IF NEW.draft_before_disconnect THEN NEW.status_before_disconnect := 'pending_rights'; END IF;
    ELSIF TG_OP = 'UPDATE' AND OLD.profile_draft AND NEW.status = 'disconnected' THEN
        NEW.draft_before_disconnect := true;
    END IF;

    IF NEW.status = 'draft' THEN
        NEW.status := 'pending_rights';
        NEW.profile_draft := true;
    ELSIF legacy AND (NEW.status = 'moderation' OR
            (TG_OP = 'UPDATE' AND OLD.profile_draft AND NEW.status = 'pending_rights')) THEN
        -- A legacy writer has no submit flag. Preserve its implied submission
        -- only if the resultant profile satisfies the new queue requirements.
        -- Reference locks serialize this check with category/format withdrawal.
        NEW.profile_draft := false;
        IF NEW.organization_id IS NULL THEN
            NEW.status := 'unclaimed';
            NEW.unclaimed_since := coalesce(NEW.unclaimed_since, now());
        ELSIF NOT NEW.bot_is_admin OR NOT (NEW.bot_permissions @> ARRAY['write','delete']) THEN
            NEW.status := 'pending_rights';
            NEW.status_reason := 'missing_rights';
        ELSE
            PERFORM id FROM channel_category WHERE id=NEW.category_id AND is_active FOR SHARE;
            IF FOUND AND coalesce(char_length(NEW.description), 0) <= 2000
                AND coalesce(char_length(NEW.rkn_number), 0) <= 50 AND
                (NEW.subscribers_count <= TG_ARGV[0]::integer OR
                 (NEW.rkn_status <> 'rejected' AND coalesce(NEW.rkn_number, '') ~ '[^[:space:]\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\u0085]')) THEN
                SELECT bool_and(offers.amount BETWEEN TG_ARGV[1]::bigint AND 1000000000)
                INTO valid_prices FROM (
                    SELECT p.amount FROM channel_price p JOIN placement_format f ON f.id=p.format_id
                    WHERE p.channel_id=NEW.id AND p.is_enabled AND f.is_active
                    ORDER BY f.position, f.id FOR SHARE OF f
                ) offers;
            END IF;
            NEW.profile_draft := NOT coalesce(valid_prices, false);
            NEW.status := CASE WHEN NEW.profile_draft THEN 'pending_rights' ELSE 'moderation' END;
            NEW.status_reason := NULL;
        END IF;
    ELSE
        NEW.profile_draft := false;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
