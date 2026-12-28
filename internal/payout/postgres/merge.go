package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/tx"
)

func (s *Store) BankDetails(ctx context.Context, org uuid.UUID) (domain.BankDetails, error) {
	var b domain.BankDetails
	err := db.Conn(ctx, s.pool).QueryRow(ctx, `SELECT name,inn,coalesce(kpp,''),coalesce(bank_account,''),coalesce(bank_name,''),
 coalesce(bank_bik,''),coalesce(bank_corr_account,''),coalesce(vat_rate,'') FROM organization
 WHERE id=$1 AND legal_type='legal_entity'`, org).Scan(&b.Name, &b.INN, &b.KPP, &b.Account, &b.Bank, &b.BIK, &b.Correspondent, &b.VAT)
	return b, err
}

func (s *Store) MergeCandidates(ctx context.Context, org uuid.UUID, start, end time.Time, lock bool) ([]domain.MergeLine, error) {
	query := `SELECT m.id,m.placement_id,m.amount,m.accepted_at,m.method,o.number,c.title
 FROM mergeable_payout m JOIN placement pl ON pl.id=m.placement_id
 JOIN "order" o ON o.id=pl.order_id JOIN channel c ON c.id=pl.channel_id
 WHERE m.blogger_organization_id=$1 AND m.accepted_at>=$2 AND m.accepted_at<$3 ORDER BY m.id LIMIT 1001`
	if lock {
		query += " FOR UPDATE OF pl"
	}
	rows, err := db.Conn(ctx, s.pool).Query(ctx, query, org, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var lines []domain.MergeLine
	for rows.Next() {
		var l domain.MergeLine
		if err := rows.Scan(&l.PayoutID, &l.PlacementID, &l.Amount, &l.AcceptedAt, &l.Method, &l.OrderNumber, &l.ChannelTitle); err != nil {
			return nil, err
		}
		lines = append(lines, l)
	}
	return lines, rows.Err()
}

func (s *Store) ArchiveUnsubmitted(ctx context.Context, id uuid.UUID) error {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return domain.ErrInvalidPayoutState
	}
	var archived bool
	if err := conn.QueryRow(ctx, "SELECT archive_unsubmitted_payout($1)", id).Scan(&archived); err != nil {
		return err
	}
	if !archived {
		return domain.ErrInvalidPayoutState
	}
	return nil
}
