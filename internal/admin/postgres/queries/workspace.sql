-- name: WorkspaceAttention :one
WITH params AS (
  SELECT sqlc.arg(calculated_at)::timestamptz AS at, sqlc.arg(scheduled_grace_seconds)::bigint * interval '1 second' AS grace,
         sqlc.arg(senior)::boolean AS senior, sqlc.arg(ord_enabled)::boolean AS ord_enabled,
         sqlc.arg(support_bot)::text AS support_bot, sqlc.arg(kind)::text AS kind
), issues AS (
  SELECT 'placement'::text kind, p.id, ''::text subtype,
         CASE WHEN pub.id IS NULL THEN 'publication_overdue' ELSE 'removal_overdue' END reason_code,
         CASE WHEN pub.id IS NULL THEN p.publish_at ELSE COALESCE(p.remove_at, pub.updated_at) END since,
         CASE WHEN pub.id IS NULL THEN p.publish_at + (SELECT grace FROM params)
              ELSE COALESCE(p.remove_at, pub.updated_at) END due_at, p.status
  FROM placement p LEFT JOIN publication pub ON pub.placement_id=p.id
  WHERE (p.status='scheduled' AND pub.id IS NULL AND p.publish_at + (SELECT grace FROM params) <= (SELECT at FROM params))
     OR (pub.id IS NOT NULL AND pub.removed_at IS NULL
         AND (pub.removal_overdue OR (p.status='published' AND p.remove_at < (SELECT at FROM params))))
  UNION ALL
  SELECT 'bank_transaction', b.id, '', 'bank_unmatched', b.updated_at, NULL, b.match_status
  FROM bank_transaction b WHERE (SELECT senior FROM params) AND b.match_status='unmatched'
  UNION ALL
  SELECT 'ord', e.id, e.subtype, 'ord_error', e.updated_at, NULL, e.sync_status FROM (
    SELECT id, 'organization'::text subtype, updated_at, sync_status FROM ord_organization
    UNION ALL SELECT id, 'contract', updated_at, sync_status FROM ord_contract
    UNION ALL SELECT id, 'platform', updated_at, sync_status FROM ord_platform
    UNION ALL SELECT id, 'creative', updated_at, sync_status FROM creative
    UNION ALL SELECT id, 'statistics', updated_at, sync_status FROM ord_statistics
    UNION ALL SELECT id, 'invoice', updated_at, sync_status FROM ord_invoice
    UNION ALL SELECT ord_invoice_id, 'invoice_creatives', updated_at, sync_status FROM ord_invoice_creatives
  ) e WHERE (SELECT ord_enabled FROM params) AND e.sync_status='error'
  UNION ALL
  SELECT 'support', c.id, '', 'support_overdue', incoming.event_at, incoming.event_at+interval '1 hour', c.status
  FROM support_conversation c
  JOIN LATERAL (
    SELECT m.event_at FROM support_message m
    WHERE m.conversation_id=c.id AND m.sequence>c.answered_through AND m.direction='inbound' AND NOT m.deleted
    ORDER BY m.sequence LIMIT 1
  ) incoming ON true
  WHERE c.bot_id=(SELECT support_bot FROM params) AND c.status='open' AND c.last_incoming>c.answered_through
    AND incoming.event_at+interval '1 hour' <= (SELECT at FROM params)
), matched AS (
  SELECT * FROM issues WHERE (SELECT kind FROM params)='' OR kind=(SELECT kind FROM params)
), page AS (
  SELECT * FROM matched ORDER BY due_at NULLS LAST, since, kind, id, subtype
  LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off)::bigint
)
SELECT (SELECT count(*)::int FROM matched) AS total,
       COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY due_at NULLS LAST, since, kind, id, subtype) FROM page), '[]'::jsonb)::jsonb AS items;

-- name: WorkspaceOrganizationSummary :one
SELECT
    (SELECT count(*)::int FROM channel c WHERE c.organization_id=org.id AND c.status<>'unclaimed') AS channels,
    (SELECT count(*)::int FROM "order" o WHERE o.organization_id=org.id) AS advertiser_orders,
    (SELECT count(DISTINCT p.order_id)::int FROM placement p WHERE p.blogger_organization_id=org.id) AS blogger_orders,
    (SELECT count(*)::int FROM placement p JOIN "order" o ON o.id=p.order_id WHERE o.organization_id=org.id) AS advertiser_placements,
    (SELECT count(*)::int FROM placement p WHERE p.blogger_organization_id=org.id) AS blogger_placements,
    (SELECT count(*)::int FROM dispute d JOIN placement p ON p.id=d.placement_id JOIN "order" o ON o.id=p.order_id WHERE o.organization_id=org.id) AS advertiser_disputes,
    (SELECT count(*)::int FROM dispute d JOIN placement p ON p.id=d.placement_id WHERE p.blogger_organization_id=org.id) AS blogger_disputes,
    CASE WHEN @senior::boolean THEN (SELECT count(*)::int FROM invoice i WHERE i.organization_id=org.id) ELSE 0 END::int AS invoices,
    CASE WHEN @senior::boolean THEN (
      SELECT count(*)::int FROM payout p WHERE p.blogger_organization_id=org.id
      AND NOT EXISTS (SELECT 1 FROM payout newer WHERE newer.placement_id=p.placement_id AND newer.attempt>p.attempt)
    ) ELSE 0 END::int AS payouts
FROM organization org WHERE org.id = @organization_id AND NOT org.is_platform;
