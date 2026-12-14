-- name: GetReviewDefault :one
SELECT manual,revision FROM payout_review_default WHERE singleton;

-- name: SetReviewDefault :execrows
UPDATE payout_review_default SET manual=$1,revision=revision+1 WHERE singleton AND revision=$2 AND manual<>$1;

-- name: GetReviewMode :one
SELECT manual FROM payout_review_mode WHERE payout_id=$1;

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
