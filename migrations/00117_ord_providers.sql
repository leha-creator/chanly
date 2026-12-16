-- +goose Up
-- Existing jobs and external IDs all belong to Yandex. Invoice line delivery
-- inherits its provider from the header and cannot override it.
ALTER TABLE ord_organization ADD COLUMN provider text NOT NULL DEFAULT 'yandex_ord'
    CHECK (provider IN ('yandex_ord', 'vk_ord'));
ALTER TABLE ord_contract ADD COLUMN provider text NOT NULL DEFAULT 'yandex_ord'
    CHECK (provider IN ('yandex_ord', 'vk_ord'));
ALTER TABLE ord_platform ADD COLUMN provider text NOT NULL DEFAULT 'yandex_ord'
    CHECK (provider IN ('yandex_ord', 'vk_ord'));
ALTER TABLE creative ADD COLUMN provider text NOT NULL DEFAULT 'yandex_ord'
    CHECK (provider IN ('yandex_ord', 'vk_ord'));
ALTER TABLE ord_statistics ADD COLUMN provider text NOT NULL DEFAULT 'yandex_ord'
    CHECK (provider IN ('yandex_ord', 'vk_ord'));
ALTER TABLE ord_invoice ADD COLUMN provider text NOT NULL DEFAULT 'yandex_ord'
    CHECK (provider IN ('yandex_ord', 'vk_ord'));

ALTER TABLE ord_organization DROP CONSTRAINT ord_organization_organization_id_key,
    ADD CONSTRAINT ord_organization_organization_id_key UNIQUE (organization_id, provider);
ALTER TABLE ord_contract DROP CONSTRAINT ord_contract_parties_key,
    ADD CONSTRAINT ord_contract_parties_key UNIQUE (kind, client_organization_id, contractor_organization_id, provider);
ALTER TABLE ord_platform DROP CONSTRAINT ord_platform_channel_id_key,
    ADD CONSTRAINT ord_platform_channel_id_key UNIQUE (channel_id, provider);

-- +goose Down
-- Refuse to discard the routing information when external registrations exist.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM ord_organization WHERE provider <> 'yandex_ord')
        OR EXISTS (SELECT 1 FROM ord_contract WHERE provider <> 'yandex_ord')
        OR EXISTS (SELECT 1 FROM ord_platform WHERE provider <> 'yandex_ord')
        OR EXISTS (SELECT 1 FROM creative WHERE provider <> 'yandex_ord')
        OR EXISTS (SELECT 1 FROM ord_statistics WHERE provider <> 'yandex_ord')
        OR EXISTS (SELECT 1 FROM ord_invoice WHERE provider <> 'yandex_ord') THEN
        RAISE EXCEPTION 'Cannot remove ORD providers while non-Yandex objects exist';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE ord_platform DROP CONSTRAINT ord_platform_channel_id_key,
    ADD CONSTRAINT ord_platform_channel_id_key UNIQUE (channel_id);
ALTER TABLE ord_contract DROP CONSTRAINT ord_contract_parties_key,
    ADD CONSTRAINT ord_contract_parties_key UNIQUE (kind, client_organization_id, contractor_organization_id);
ALTER TABLE ord_organization DROP CONSTRAINT ord_organization_organization_id_key,
    ADD CONSTRAINT ord_organization_organization_id_key UNIQUE (organization_id);
ALTER TABLE ord_invoice DROP COLUMN provider;
ALTER TABLE ord_statistics DROP COLUMN provider;
ALTER TABLE creative DROP COLUMN provider;
ALTER TABLE ord_platform DROP COLUMN provider;
ALTER TABLE ord_contract DROP COLUMN provider;
ALTER TABLE ord_organization DROP COLUMN provider;
