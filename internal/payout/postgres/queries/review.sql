-- name: GetReviewDefault :one
SELECT manual,revision FROM payout_review_default WHERE singleton;

-- name: SetReviewDefault :execrows
UPDATE payout_review_default SET manual=$1,revision=revision+1 WHERE singleton AND revision=$2 AND manual<>$1;

-- name: GetReviewMode :one
SELECT manual, release_revision FROM payout_review_mode WHERE payout_id=$1;

-- name: GetStepApproval :one
SELECT * FROM payout_step_approval WHERE payout_id=$1 AND action=$2;

-- name: AddStepApproval :execrows
INSERT INTO payout_step_approval(payout_id,action,task_id,provider_status,commission,admin_id,approved_at)
VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING;

-- name: ListManualReviews :many
SELECT r.payout_id FROM payout_review_mode r
LEFT JOIN rocketwork_workflow w ON w.payout_id=r.payout_id
WHERE r.payout_id=ANY(sqlc.arg(ids)::uuid[])
 AND (r.manual OR coalesce((w.terms->>'create_only_until')::bigint,0)<>0);

-- name: EnableAutomaticReview :execrows
UPDATE payout_review_mode SET manual=false, release_revision=release_revision+1
WHERE payout_id=$1 AND manual AND release_revision=$2;

-- name: EnableManualReview :execrows
UPDATE payout_review_mode SET manual=true WHERE payout_id=$1 AND NOT manual;

-- name: PayoutDepositWait :one
SELECT coalesce((SELECT last_error FROM job
WHERE dedupe_key=$1 AND status IN ('pending','running') AND kind='send_payout'
AND last_error LIKE 'rocketwork deposit is insufficient: deposit %' LIMIT 1),'')::text;

-- name: PayoutPreparationFailure :one
SELECT coalesce((SELECT CASE WHEN j.last_error LIKE '%: act row' THEN 'act_row' ELSE 'failed' END
FROM job j WHERE j.dedupe_key IN ('send_payout:' || (sqlc.arg(payout_id)::uuid)::text,'poll_payout:' || (sqlc.arg(payout_id)::uuid)::text)
AND j.kind IN ('send_payout','poll_payout') AND j.status='failed'
AND NOT EXISTS (SELECT 1 FROM job live WHERE live.dedupe_key IN ('send_payout:' || (sqlc.arg(payout_id)::uuid)::text,'poll_payout:' || (sqlc.arg(payout_id)::uuid)::text)
  AND live.kind IN ('send_payout','poll_payout') AND live.status IN ('pending','running'))
ORDER BY j.updated_at DESC LIMIT 1),'')::text;
