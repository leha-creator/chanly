-- name: GetOrdProvider :one
SELECT provider FROM ord_organization WHERE sqlc.arg(object_type)::text = 'organization' AND id = sqlc.arg(id)::uuid
UNION ALL
SELECT provider FROM ord_contract WHERE sqlc.arg(object_type)::text = 'contract' AND id = sqlc.arg(id)::uuid
UNION ALL
SELECT provider FROM ord_platform WHERE sqlc.arg(object_type)::text = 'platform' AND id = sqlc.arg(id)::uuid
UNION ALL
SELECT provider FROM creative WHERE sqlc.arg(object_type)::text = 'creative' AND id = sqlc.arg(id)::uuid
UNION ALL
SELECT provider FROM ord_statistics WHERE sqlc.arg(object_type)::text = 'statistics' AND id = sqlc.arg(id)::uuid
UNION ALL
SELECT provider FROM ord_invoice WHERE sqlc.arg(object_type)::text IN ('invoice', 'invoice_creatives') AND id = sqlc.arg(id)::uuid;
