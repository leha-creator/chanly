-- +goose Up
ALTER TABLE channel_author_message ADD COLUMN created_at timestamptz;

-- Enqueue and its audit record were written in the same transaction. The
-- original writer used UUIDv7 for every message, which also preserves the
-- creation millisecond if historical audit records have been pruned.
UPDATE channel_author_message m
SET created_at = coalesce((
    SELECT min(a.created_at) FROM audit_log a
    WHERE a.object_type='channel' AND a.object_id=m.channel_id::text
      AND a.action='channel.author_message.queued' AND a.data->>'message_id'=m.id::text
), to_timestamp(('x' || left(replace(m.id::text,'-',''),12))::bit(48)::bigint / 1000.0));

ALTER TABLE channel_author_message ALTER COLUMN created_at SET NOT NULL;
ALTER TABLE channel_author_message ALTER COLUMN created_at SET DEFAULT now();
CREATE INDEX channel_author_message_history_idx ON channel_author_message(channel_id,created_at DESC,id DESC);

-- +goose Down
ALTER TABLE channel_author_message DROP COLUMN created_at;
