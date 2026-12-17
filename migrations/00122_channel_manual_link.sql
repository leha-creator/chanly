-- +goose Up
-- release: expand
ALTER TABLE channel ADD COLUMN manual_link text;
-- +goose Down
ALTER TABLE channel DROP COLUMN manual_link;
