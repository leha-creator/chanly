-- name: SetChannelAuthor :exec
INSERT INTO channel_author(channel_id,organization_id,user_id,linked_at,max_user_id,max_verified_at)
VALUES (@channel_id,@organization_id,@user_id,@linked_at,sqlc.narg(max_user_id),sqlc.narg(max_verified_at));

-- name: RefreshChannelAuthorMAX :exec
UPDATE channel_author SET max_user_id = @max_user_id,max_verified_at = @max_verified_at
WHERE channel_id = @channel_id AND organization_id = @organization_id AND user_id = @user_id
  AND (max_verified_at IS NULL OR max_verified_at < @max_verified_at);

-- name: RecordLinkCodeAuthor :exec
INSERT INTO channel_author(channel_id,organization_id,user_id,linked_at)
SELECT @channel_id::uuid, a.organization_id,a.actor_user_id,@linked_at::timestamptz FROM audit_log a
WHERE a.action='channel.link_code_created' AND a.object_type='auth_code' AND a.object_id = @code_id
  AND a.actor_type='blogger' AND a.organization_id = @organization_id::uuid AND a.actor_user_id IS NOT NULL;

-- name: ChannelAuthorContacts :many
WITH author AS (
    SELECT a.user_id,u.email::text AS email,a.max_user_id,a.max_verified_at
    FROM channel_author a
    JOIN channel c ON c.id=a.channel_id AND c.organization_id=a.organization_id
    JOIN organization o ON o.id=a.organization_id AND o.status='active'
    JOIN organization_member m ON m.organization_id=o.id AND m.user_id=a.user_id AND m.created_at<=a.linked_at
    JOIN "user" u ON u.id=m.user_id AND u.status='active' AND u.anonymized_at IS NULL
    WHERE a.channel_id = @id
), max_candidates AS (
    SELECT b.user_id,b.max_user_id,b.connected_at AS verified FROM user_notification_max_bot b JOIN author a USING(user_id)
    UNION ALL
    SELECT a.user_id,a.max_user_id,a.max_verified_at FROM author a
    LEFT JOIN channel_author_max_reset r USING(user_id)
    WHERE a.max_user_id IS NOT NULL AND (r.reset_at IS NULL OR a.max_verified_at>r.reset_at)
), unique_max AS (
    SELECT user_id, min(max_user_id) AS max_user_id, max(verified) AS verified
    FROM max_candidates GROUP BY user_id HAVING count(DISTINCT max_user_id)=1
), contacts AS (
    SELECT a.user_id,'email'::text AS method,a.email AS address,''::text AS version FROM author a WHERE a.email<>''
    UNION ALL
    SELECT b.user_id,'telegram_bot',b.telegram_user_id::text,b.connected_at::text FROM user_notification_telegram_bot b
    JOIN author a USING(user_id) WHERE NOT EXISTS (SELECT 1 FROM user_notification_telegram_bot other
        WHERE other.telegram_user_id=b.telegram_user_id AND other.user_id<>b.user_id)
    UNION ALL
    SELECT m.user_id,'max_bot',m.max_user_id::text,m.verified::text FROM unique_max m
    WHERE NOT EXISTS (SELECT 1 FROM user_notification_max_bot b WHERE b.max_user_id=m.max_user_id AND b.user_id<>m.user_id)
      AND NOT EXISTS (SELECT 1 FROM channel_author other LEFT JOIN channel_author_max_reset r ON r.user_id=other.user_id
          WHERE other.max_user_id=m.max_user_id AND other.user_id<>m.user_id
            AND (r.reset_at IS NULL OR other.max_verified_at>r.reset_at))
)
SELECT coalesce(p.user_id,'00000000-0000-0000-0000-000000000000'::uuid)::uuid AS user_id,
       coalesce(p.method,'')::text AS method,coalesce(p.address,'')::text AS address,coalesce(p.version,'')::text AS version
FROM channel c LEFT JOIN contacts p ON true WHERE c.id = @id ORDER BY method;

-- name: LockAuthorMessageChannel :one
SELECT id FROM channel WHERE id = @id FOR UPDATE;

-- name: FindAuthorMessage :one
SELECT * FROM channel_author_message WHERE channel_id = @channel_id AND admin_id = @admin_id AND idempotency_key = @idempotency_key;

-- name: InsertAuthorMessage :exec
INSERT INTO channel_author_message(id,channel_id,admin_id,idempotency_key,method,body,recipient_hash,status,created_at)
VALUES (@id,@channel_id,@admin_id,@idempotency_key,@method,@body,@recipient_hash,'queued',@created_at);

-- name: AuthorHistoryChannelExists :one
SELECT EXISTS(SELECT 1 FROM channel WHERE id = @channel_id);

-- name: AuthorHistoryCursorTime :one
SELECT created_at FROM channel_author_message WHERE channel_id = @channel_id AND id = @id;

-- name: ListAuthorMessageHistory :many
SELECT m.id, m.created_at, m.method, m.body, m.status,
    CASE WHEN u.anonymized_at IS NULL THEN u.email::text ELSE '' END::text AS actor_email
FROM channel_author_message m JOIN "user" u ON u.id=m.admin_id
WHERE m.channel_id = @channel_id AND (NOT @has_cursor::boolean OR
    (m.created_at,m.id) < (@after_at::timestamptz,@after_id::uuid))
ORDER BY m.created_at DESC,m.id DESC LIMIT @lim;

-- name: LockAuthorMessage :one
SELECT * FROM channel_author_message WHERE id = @id FOR UPDATE;

-- name: AuthorMessageAdminActive :one
SELECT EXISTS(SELECT 1 FROM "user" WHERE id = @id AND status='active' AND admin_role IN ('senior','moderator'));

-- name: SetAuthorMessageStatus :exec
UPDATE channel_author_message SET status = @status WHERE id = @id;
