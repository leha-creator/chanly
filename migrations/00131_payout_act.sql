-- +goose Up
-- Один оригинал на выплату. При объединении неоплаченных выплат исходные
-- попытки удаляются, документ новой выплаты собирается по составу периода.
CREATE TABLE payout_act (
    payout_id uuid PRIMARY KEY REFERENCES payout(id) ON DELETE CASCADE,
    pdf bytea NOT NULL CHECK (octet_length(pdf) > 0),
    generated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE payout_act;
