-- +goose Up
CREATE TABLE channel_author (
    channel_id uuid PRIMARY KEY REFERENCES channel(id),
    organization_id uuid NOT NULL REFERENCES organization(id),
    user_id uuid NOT NULL REFERENCES "user"(id),
    linked_at timestamptz NOT NULL,
    max_user_id bigint CHECK (max_user_id > 0),
    max_verified_at timestamptz,
    CHECK ((max_user_id IS NULL) = (max_verified_at IS NULL))
);
CREATE INDEX channel_author_max_idx ON channel_author(max_user_id) WHERE max_user_id IS NOT NULL;
CREATE INDEX channel_author_user_idx ON channel_author(user_id);
CREATE INDEX user_notification_max_recipient_idx ON user_notification_max_bot(max_user_id);
CREATE INDEX user_notification_telegram_recipient_idx ON user_notification_telegram_bot(telegram_user_id);

-- An unlink (including unlinking a dialog-only recipient) invalidates earlier MAX proofs.
CREATE TABLE channel_author_max_reset (
    user_id uuid PRIMARY KEY REFERENCES "user"(id),
    reset_at timestamptz NOT NULL
);
-- Historical attempts have no disconnect timestamp. Withhold an older dialog fallback
-- where an explicit settings binding may already have been revoked.
INSERT INTO channel_author_max_reset
SELECT user_id, connected_at FROM user_notification_max_bot
UNION ALL
SELECT DISTINCT c.user_id, now() FROM notification_max_bot_connection c
WHERE c.status='expired' AND NOT EXISTS (SELECT 1 FROM user_notification_max_bot b WHERE b.user_id=c.user_id);

-- Only the original link identifies the author. Reconnecting an already claimed channel
-- from another cabinet account must never transfer authorship.
WITH first_link AS (
    SELECT DISTINCT ON (a.object_id) a.object_id, a.organization_id, a.actor_user_id, a.actor_type, a.data, a.created_at
    FROM audit_log a WHERE a.action='channel.linked' AND a.object_type='channel'
    ORDER BY a.object_id, a.created_at, a.id
), initial_link AS (
    SELECT c.id AS channel_id,a.* FROM first_link a
    JOIN channel c ON c.id::text=a.object_id AND c.organization_id=a.organization_id
    WHERE EXISTS (SELECT 1 FROM audit_log initial WHERE initial.object_type='channel'
      AND initial.object_id=a.object_id AND initial.organization_id=a.organization_id
      AND initial.action='channel.status_changed' AND initial.data->>'from'='unclaimed'
      AND initial.created_at<=a.created_at)
)
INSERT INTO channel_author(channel_id, organization_id, user_id, linked_at)
SELECT channel_id, organization_id, actor_user_id, created_at FROM initial_link
WHERE actor_type='blogger' AND actor_user_id IS NOT NULL
UNION ALL
-- A legacy public code identifies its cabinet issuer only. Issuance and audit are
-- atomic. Accept the issuer when every possible issuance up to the initial claim
-- is attributed to the same person, including any unscoped historical entries.
SELECT l.channel_id,l.organization_id,(array_agg(DISTINCT i.actor_user_id))[1],l.created_at
FROM initial_link l JOIN audit_log i ON i.action='channel.link_code_created'
  AND i.object_type='auth_code' AND i.created_at<=l.created_at
  AND (i.organization_id=l.organization_id OR i.organization_id IS NULL)
WHERE l.actor_type='system' AND l.data ? 'status' AND NOT (l.data ? 'method')
GROUP BY l.channel_id,l.organization_id,l.created_at
HAVING bool_and(i.organization_id IS NOT NULL AND i.actor_type='blogger' AND i.actor_user_id IS NOT NULL)
   AND count(DISTINCT i.actor_user_id)=1;

-- The latest audited bot dialog must still have its matching completed session.
-- Retention may already have removed it. A channel's added_by_max_user_id is not proof.
WITH latest_dialog AS (
    SELECT DISTINCT ON (a.object_id,a.actor_user_id) a.object_id,a.organization_id,a.actor_user_id,a.created_at
    FROM audit_log a WHERE a.action='channel.linked' AND a.object_type='channel'
      AND a.actor_type='blogger' AND a.data->>'method'='bot_dialog'
    ORDER BY a.object_id,a.actor_user_id,a.created_at DESC,a.id DESC
), proof AS (
    SELECT s.channel_id,s.user_id,s.organization_id,min(s.max_user_id) AS max_id,min(s.token_used_at) AS verified_at
    FROM channel_connection s JOIN latest_dialog d
      ON d.object_id=s.channel_id::text AND d.actor_user_id=s.user_id AND d.organization_id=s.organization_id
      AND d.created_at BETWEEN s.token_used_at AND s.updated_at
    WHERE s.status='connected' AND s.channel_name IS NULL AND s.max_user_id>0
    GROUP BY s.channel_id,s.user_id,s.organization_id HAVING count(DISTINCT s.max_user_id)=1
)
UPDATE channel_author a SET max_user_id=p.max_id,max_verified_at=p.verified_at FROM proof p
WHERE a.channel_id=p.channel_id AND a.organization_id=p.organization_id AND a.user_id=p.user_id;

CREATE TABLE channel_author_message (
    id uuid PRIMARY KEY,
    channel_id uuid NOT NULL REFERENCES channel(id),
    admin_id uuid NOT NULL REFERENCES "user"(id),
    idempotency_key text NOT NULL,
    method text NOT NULL CHECK (method IN ('email','max_bot','telegram_bot')),
    body text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
    recipient_hash text NOT NULL,
    status text NOT NULL CHECK (status IN ('queued','sending','sent','suppressed','failed','unknown')),
    UNIQUE (channel_id,admin_id,idempotency_key)
);

-- +goose Down
DROP INDEX user_notification_telegram_recipient_idx;
DROP INDEX user_notification_max_recipient_idx;
DROP TABLE channel_author_message;
DROP TABLE channel_author_max_reset;
DROP TABLE channel_author;
