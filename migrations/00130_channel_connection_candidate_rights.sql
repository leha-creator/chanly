-- +goose Up
ALTER TABLE channel_connection_candidate
    ADD COLUMN IF NOT EXISTS requires_bot_rights boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE channel_connection_candidate DROP COLUMN requires_bot_rights;
