-- Попытки выплат (04 §7, S-15, S-19).

-- name: InsertPayout :exec
INSERT INTO payout (id, placement_id, blogger_organization_id, method, rocketwork_contractor_id, amount, attempt,
    status, external_id, provider_fee, receipt_url, bank_reference, failure_code, failure_message, sent_at,
    completed_at, idempotency_key, lock_version, created_by, created_at, updated_at)
VALUES (@id, @placement_id, @blogger_organization_id, @method, @rocketwork_contractor_id, @amount, @attempt,
    @status, @external_id, @provider_fee, @receipt_url, @bank_reference, @failure_code, @failure_message, @sent_at,
    @completed_at, @idempotency_key, 0, @created_by, @created_at, @updated_at);

-- name: GetPayout :one
SELECT * FROM payout WHERE id = @id;

-- name: GetPayoutForUpdate :one
SELECT * FROM payout WHERE id = @id FOR UPDATE;

-- name: GetPayoutByExternalID :one
SELECT * FROM payout WHERE external_id = @external_id;

-- name: GetPayoutByExternalIDForUpdate :one
SELECT * FROM payout WHERE external_id = @external_id FOR UPDATE;

-- name: GetLatestPayout :one
SELECT * FROM payout WHERE placement_id = @placement_id ORDER BY attempt DESC LIMIT 1;

-- name: GetLatestPayoutForUpdate :one
SELECT * FROM payout WHERE placement_id = @placement_id ORDER BY attempt DESC LIMIT 1 FOR UPDATE;

-- name: UpdatePayout :execrows
-- Оптимистическая блокировка: строка меняется только при совпадении lock_version.
UPDATE payout SET status = @status, external_id = @external_id, provider_fee = @provider_fee,
    receipt_url = @receipt_url, bank_reference = @bank_reference, failure_code = @failure_code,
    failure_message = @failure_message, sent_at = @sent_at, completed_at = @completed_at,
    lock_version = lock_version + 1, updated_at = @updated_at
WHERE id = @id AND lock_version = @lock_version;

-- name: ListPayouts :many
SELECT * FROM payout
WHERE blogger_organization_id = @organization_id
  AND (NOT @has_cursor::bool OR (created_at, id) < (@cursor_at::timestamptz, @cursor_id::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: PayoutSummary :one
-- Итог blg/payouts: получено и в работе; count — для PageMeta.total.
SELECT
    coalesce(sum(amount) FILTER (WHERE status = 'succeeded'), 0)::bigint AS received,
    coalesce(sum(amount) FILTER (WHERE status IN ('created', 'sent')), 0)::bigint AS in_progress,
    count(*)::int AS n
FROM payout WHERE blogger_organization_id = @organization_id;

-- name: SucceededSum :one
-- Годовой лимит самозанятого (R-13): выплаты, завершённые в [from, to).
SELECT coalesce(sum(amount), 0)::bigint AS total FROM payout
WHERE blogger_organization_id = @organization_id AND status = 'succeeded'
  AND completed_at >= @from_at AND completed_at < @to_at;

-- name: AdminListPayouts :many
SELECT * FROM payout
WHERE (@status::text = '' OR status = @status)
  AND (NOT @has_org::bool OR blogger_organization_id = @organization_id)
  AND (NOT @has_from::bool OR created_at >= @from_at)
  AND (NOT @has_to::bool OR created_at < @to_at)
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: AdminRegistry :one
-- Classify the latest attempt before pagination. Filters apply to all queue totals.
WITH candidates AS (
 SELECT stopped.payout_key IS NOT NULL AS preparation_failed,
        p.id, p.created_at, p.amount, p.status, p.method, p.sent_at, p.completed_at,
        p.external_id, p.reconciliation_required, w.task_id, w.phase, w.observed_status,
        COALESCE(r.manual, false) OR COALESCE((w.terms->>'create_only_until')::bigint,0) <> 0 AS manual,
        COALESCE((w.terms->>'create_only_until')::bigint,0) AS create_until,
        COALESCE((w.terms->>'act_required')::boolean,false) AS needs_act,
        COALESCE((w.documents->>'stage_since')::timestamptz,
                 (w.documents->>'provider_updated_at')::timestamptz, p.sent_at, p.created_at) AS observed_at,
        w.payout_id IS NOT NULL AND (w.environment <> @environment::text OR w.account_key <> @account_key::text) AS foreign_scope,
        EXISTS (SELECT 1 FROM job j WHERE j.dedupe_key='send_payout:'||p.id::text
                AND j.kind='send_payout' AND j.status IN ('pending','running')
                AND j.last_error LIKE 'rocketwork deposit is insufficient: deposit %') AS deposit_wait,
        CASE WHEN w.task_id IS NULL THEN 'create'
             WHEN w.observed_status='completed' THEN 'pay'
             WHEN w.observed_status='accepting' AND orig.evidence='verified_preflight_block' THEN 'resume_sign_act'
             WHEN w.observed_status='accepting' THEN 'sign_act' ELSE '' END AS next_step
 FROM payout p
 JOIN organization org ON org.id=p.blogger_organization_id
 JOIN placement pl ON pl.id=p.placement_id
 JOIN "order" ord ON ord.id=pl.order_id
 JOIN channel ch ON ch.id=pl.channel_id
 LEFT JOIN rocketwork_workflow w ON w.payout_id=p.id
 LEFT JOIN (
   SELECT DISTINCT split_part(j.dedupe_key, ':', 2) AS payout_key
   FROM job j
   WHERE j.kind IN ('send_payout','poll_payout') AND j.status='failed'
     AND NOT EXISTS (
       SELECT 1 FROM job live WHERE live.status IN ('pending','running')
       AND live.dedupe_key IN ('send_payout:'||split_part(j.dedupe_key, ':', 2),
                               'poll_payout:'||split_part(j.dedupe_key, ':', 2))
     )
 ) stopped ON stopped.payout_key=p.id::text
 LEFT JOIN payout_review_mode r ON r.payout_id=p.id
 LEFT JOIN rocketwork_operation orig ON orig.payout_id=p.id AND orig.action='sign_act'
 WHERE NOT EXISTS (SELECT 1 FROM payout newer WHERE newer.placement_id=p.placement_id AND newer.attempt>p.attempt)
   AND (@status::text='' OR p.status = @status)
   AND (NOT @has_org::bool OR p.blogger_organization_id = @organization_id::uuid)
   AND (NOT @has_from::bool OR p.created_at >= @from_at)
   AND (NOT @has_to::bool OR p.created_at < @to_at)
   AND (@needle::text='' OR strpos(lower(org.name),lower(@needle))>0 OR strpos(lower(ch.title),lower(@needle))>0
        OR ord.number::text = @needle OR EXISTS (
           SELECT 1 FROM payout_period h JOIN payout_period_item i ON i.period_id=h.id
           JOIN placement pl2 ON pl2.id=i.placement_id JOIN "order" ord2 ON ord2.id=pl2.order_id
           JOIN channel ch2 ON ch2.id=pl2.channel_id WHERE h.anchor_id=p.placement_id
           AND (ord2.number::text = @needle OR strpos(lower(ch2.title),lower(@needle))>0))
        OR EXISTS (SELECT 1 FROM payout history
           LEFT JOIN rocketwork_workflow hw ON hw.payout_id=history.id
           WHERE history.placement_id=p.placement_id AND (history.id::text=lower(@needle) OR hw.task_id::text = @needle)))
), stages AS MATERIALIZED (
 SELECT c.id,c.created_at,c.amount,c.task_id,
   CASE WHEN c.status='failed' THEN 'failed'
        WHEN c.status='succeeded' AND c.phase='documents' THEN 'receipt'
        WHEN c.status='succeeded' THEN 'paid'
        WHEN c.method='bank_transfer' THEN 'bank'
        WHEN c.foreign_scope OR c.phase='legacy' OR c.observed_status IN ('error','unknown','canceled') THEN 'reconcile'
        WHEN c.observed_status='paid' THEN 'settling'
        WHEN c.observed_status='paying' THEN 'paying'
        WHEN busy.state='uncertain' THEN 'reconcile'
        WHEN busy.state='in_flight' OR c.phase='cancel_requested' THEN 'running'
        WHEN op.state='rejected' AND c.next_step='create' AND op.evidence='provider_rejection' THEN 'create_failed'
        WHEN op.state='rejected' THEN 'reconcile'
        WHEN c.task_id IS NULL AND c.create_until>0 AND c.create_until<=extract(epoch FROM COALESCE(sqlc.narg(attention_at)::timestamptz, now())) THEN 'reconcile'
        WHEN c.deposit_wait THEN 'deposit'
        WHEN c.task_id IS NULL AND c.create_until>0 THEN 'running'
        WHEN c.phase IS NULL AND c.preparation_failed THEN 'preparation_failed'
        WHEN c.phase IS NULL THEN 'preparing'
        WHEN c.observed_status='draft' THEN 'agreement'
        WHEN c.observed_status='inwork' AND c.needs_act THEN 'executor_act'
        WHEN c.manual AND a.payout_id IS NULL AND c.next_step<>'' AND c.needs_act THEN c.next_step
        ELSE 'running' END::text AS stage,
   COALESCE(c.completed_at,busy.updated_at,op.updated_at,a.approved_at,c.observed_at) AS since_at,
   (c.method='rocketwork' AND c.status IN ('created','sent') AND NOT c.manual AND NOT c.foreign_scope
     AND busy.state IS NULL AND (c.phase IS NULL AND c.status='created' AND c.external_id IS NULL AND NOT c.reconciliation_required
       OR c.phase IN ('prepared','agreement','acceptance','reconcile') AND c.observed_status NOT IN ('paid','paying','canceled'))) AS switchable
 FROM candidates c
 LEFT JOIN rocketwork_operation op ON op.payout_id=c.id AND op.action=c.next_step
 LEFT JOIN payout_step_approval a ON a.payout_id=c.id AND a.action=c.next_step
 LEFT JOIN rocketwork_operation busy ON busy.payout_id=c.id AND busy.state IN ('uncertain','in_flight')
), classified AS (
 SELECT s.*, CASE WHEN s.stage IN ('preparation_failed','create_failed','reconcile','failed') THEN 'error'
        WHEN s.stage IN ('bank','deposit','create','sign_act','resume_sign_act','pay') THEN 'action'
        WHEN s.stage IN ('agreement','executor_act') THEN 'blogger'
        WHEN s.stage='paid' THEN 'paid'
        ELSE 'processing' END AS bucket
 FROM stages s
), attention AS (
 SELECT *, CASE WHEN bucket='error' THEN NULL
                WHEN stage IN ('preparing','running','paying','settling') THEN since_at+interval '30 minutes'
                ELSE since_at+interval '24 hours' END AS due_at
 FROM classified
), filtered AS (
 SELECT * FROM attention
 WHERE sqlc.narg(attention_at)::timestamptz IS NULL
    OR bucket='error' OR (stage <> 'paid' AND due_at <= sqlc.narg(attention_at)::timestamptz)
), totals AS (
 SELECT bucket,count(*) AS n,sum(amount) AS gross FROM filtered GROUP BY bucket
), page_rows AS (
 SELECT *, row_number() OVER (ORDER BY
   CASE WHEN sqlc.narg(attention_at)::timestamptz IS NOT NULL THEN due_at END NULLS LAST,
   CASE WHEN sqlc.narg(attention_at)::timestamptz IS NOT NULL THEN since_at END,
   CASE WHEN sqlc.narg(attention_at)::timestamptz IS NULL THEN created_at END DESC,
   CASE WHEN sqlc.narg(attention_at)::timestamptz IS NULL THEN id END DESC, id) AS position
 FROM filtered WHERE @bucket_filter::text='all' OR bucket = @bucket_filter
 ORDER BY position LIMIT @lim OFFSET @off::bigint
)
SELECT COALESCE((SELECT jsonb_agg(jsonb_build_object('queue',bucket,'count',n,'amount',gross)) FROM totals),'[]'::jsonb)::jsonb AS queues,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',id,'stage',stage,'since',since_at,'switchable',switchable,'task',task_id,'due_at',due_at) ORDER BY position) FROM page_rows),'[]'::jsonb)::jsonb AS entries;

-- name: RegistryPayouts :many
SELECT * FROM payout WHERE id=ANY(@ids::uuid[]) ORDER BY created_at DESC,id DESC;

-- name: RegistryWorkflows :many
SELECT * FROM rocketwork_workflow WHERE payout_id=ANY(@ids::uuid[]);

-- name: AdminPayoutTotals :many
-- Сводка реестра: число и сумма по состояниям.
SELECT status, count(*)::int AS n, coalesce(sum(amount), 0)::bigint AS amount
FROM payout
WHERE NOT EXISTS (
    SELECT 1 FROM payout newer
    WHERE newer.placement_id = payout.placement_id AND newer.attempt > payout.attempt
  )
GROUP BY status ORDER BY status;

-- name: ListPlacementPayouts :many
-- Попытки выплаты размещения для карточки администратора, новые сверху.
SELECT p.* FROM payout p WHERE p.placement_id = COALESCE(
    (SELECT h.anchor_id FROM payout_period_item i JOIN payout_period h ON h.id=i.period_id WHERE i.placement_id = @placement_id::uuid), @placement_id::uuid)
ORDER BY p.attempt DESC;
