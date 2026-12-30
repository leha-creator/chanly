package postgres

import (
	"context"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/db"
)

func (s *Store) LegalActPDF(ctx context.Context, id uuid.UUID) ([]byte, error) {
	var pdf []byte
	err := db.Conn(ctx, s.pool).QueryRow(ctx, "SELECT pdf FROM payout_act WHERE payout_id=$1", id).Scan(&pdf)
	if err != nil {
		return nil, s.fail(ctx, "legal_act_pdf", err)
	}
	return pdf, nil
}

// SaveLegalAct возвращает один и тот же оригинал при одновременных запросах обеих сторон.
func (s *Store) SaveLegalAct(ctx context.Context, id uuid.UUID, pdf []byte) ([]byte, error) {
	result, err := db.Conn(ctx, s.pool).Exec(ctx, `INSERT INTO payout_act(payout_id,pdf)
 SELECT id,$2 FROM payout WHERE id=$1 AND method='bank_transfer' AND status<>'failed'
 ON CONFLICT (payout_id) DO NOTHING`, id, pdf)
	if err != nil {
		return nil, s.fail(ctx, "save_legal_act", err)
	}
	if result.RowsAffected() == 0 {
		return s.LegalActPDF(ctx, id)
	}
	return pdf, nil
}

func (s *Store) LegalActData(ctx context.Context, p domain.Payout, lines []domain.PeriodLine) (domain.LegalAct, error) {
	doc := domain.LegalAct{Payout: p}
	conn := db.Conn(ctx, s.pool)
	b := &doc.Executor
	err := conn.QueryRow(ctx, `SELECT name,inn,coalesce(kpp,''),coalesce(address,''),coalesce(vat_rate,'')
 FROM organization WHERE id=$1 AND legal_type='legal_entity'`, p.BloggerOrganizationID).Scan(&b.Name, &b.INN, &b.KPP, &doc.Address, &b.VAT)
	if err != nil {
		return doc, s.fail(ctx, "legal_act_executor", err)
	}
	ids := make([]uuid.UUID, len(lines))
	for i, line := range lines {
		ids[i] = line.PlacementID
	}
	rows, err := conn.Query(ctx, `SELECT o.number,coalesce(nullif(c.title,''),c.id::text),
 coalesce(pub.published_at,pl.published_at),least(pub.removed_at,pl.removed_at,pl.remove_at)
 FROM unnest($1::uuid[]) WITH ORDINALITY AS item(id,position)
 JOIN placement pl ON pl.id=item.id
 JOIN "order" o ON o.id=pl.order_id JOIN channel c ON c.id=pl.channel_id
 LEFT JOIN publication pub ON pub.placement_id=pl.id
 WHERE pl.blogger_organization_id=$2 ORDER BY item.position`, ids, p.BloggerOrganizationID)
	if err != nil {
		return doc, err
	}
	defer rows.Close()
	for rows.Next() {
		var row domain.LegalActLine
		if err := rows.Scan(&row.OrderNumber, &row.Channel, &row.PublishedAt, &row.RemovedAt); err != nil {
			return doc, err
		}
		row.Amount = lines[len(doc.Lines)].Amount
		doc.Lines = append(doc.Lines, row)
	}
	if err := rows.Err(); err != nil {
		return doc, err
	}
	if len(doc.Lines) != len(lines) {
		return doc, domain.ErrInvalidPayout
	}
	return doc, nil
}
