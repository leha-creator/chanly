-- Контроль депозита и зависшие (R-12, R-14). Таблицы ledger_account, placement и
-- organization принадлежат другим модулям: здесь только чтение.

-- name: RocketworkPayable :one
-- Начислено и не выплачено блогерам, которым платим через Рокет Ворк (не юрлицам).
-- Учитываем выплату за период один раз. В paying деньги уже вычтены
-- из доступного баланса, но проводка появится только после подтверждения paid.
WITH active AS (
    SELECT p.amount, w.observed_status IN ('paying', 'paid') AS reserved,
           coalesce(approval.commission, round(p.amount::numeric / 40)) AS fee
    FROM payout p
    JOIN organization org ON org.id = p.blogger_organization_id
    LEFT JOIN rocketwork_workflow w ON w.payout_id = p.id
    LEFT JOIN LATERAL (
        SELECT a.commission FROM payout_step_approval a
        WHERE a.payout_id = p.id AND a.task_id = w.task_id AND a.action <> 'create'
        ORDER BY a.approved_at DESC LIMIT 1
    ) approval ON true
    WHERE p.method = 'rocketwork' AND p.status IN ('created', 'sent')
      AND org.legal_type <> 'legal_entity'
)
SELECT coalesce(sum(a.balance), 0)::bigint AS total,
       (SELECT coalesce(sum(amount), 0) FROM active)::bigint AS tracked,
       (SELECT coalesce(sum(fee), 0) FROM active WHERE reserved IS NOT TRUE)::bigint AS outstanding_fee,
       (SELECT coalesce(sum(amount), 0) FROM active WHERE reserved)::bigint AS reserved_amount,
       (SELECT coalesce(sum(fee), 0) FROM active WHERE reserved)::bigint AS reserved_fee
FROM ledger_account a
JOIN organization o ON o.id = a.organization_id
WHERE a.kind = 'blogger_payable' AND o.legal_type <> 'legal_entity';

-- name: RocketworkInFlight :one
-- Цена размещений таких блогеров в published и removed: будущие начисления (05 §4.3).
SELECT coalesce(sum(p.blogger_amount), 0)::bigint AS total
FROM placement p
JOIN organization o ON o.id = p.blogger_organization_id
WHERE p.status IN ('published', 'removed') AND o.legal_type <> 'legal_entity';

-- name: AcceptedUnpaid :many
-- T-12: размещение в accepted без успешной выплаты дольше порога.
SELECT p.id, p.status_changed_at FROM placement p
WHERE p.status = 'accepted' AND p.status_changed_at < @before
AND NOT EXISTS (SELECT 1 FROM payout_period_item i JOIN payout_period h ON h.id=i.period_id
                WHERE i.placement_id=p.id AND h.ends_at >= @before)
ORDER BY p.status_changed_at LIMIT 1000;

-- name: PayoutsInStatusBefore :many
SELECT id, updated_at FROM payout
WHERE status = @status AND (@method::text = '' OR method = @method) AND updated_at < @before
ORDER BY updated_at LIMIT 1000;
