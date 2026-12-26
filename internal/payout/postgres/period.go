package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/tx"
)

var _ domain.PeriodStore = (*Store)(nil)

// With an organization, return its open periods. Otherwise callers supply
// anchors from payouts already authorized for the current page.
func (s *Store) PeriodBreakdowns(ctx context.Context, anchors []uuid.UUID, org uuid.UUID) (map[uuid.UUID]domain.PeriodBreakdown, error) {
	out := make(map[uuid.UUID]domain.PeriodBreakdown)
	query := `SELECT h.anchor_id,to_char(h.starts_at AT TIME ZONE 'Europe/Moscow','YYYY-MM'),i.placement_id,i.amount,ord.number,ch.title
 FROM payout_period h JOIN payout_period_item i ON i.period_id=h.id
 JOIN placement pl ON pl.id=i.placement_id
 JOIN "order" ord ON ord.id=pl.order_id JOIN channel ch ON ch.id=pl.channel_id
 WHERE `
	var arg any
	if org != uuid.Nil {
		query += "h.organization_id=$1 AND h.closed_at IS NULL ORDER BY h.starts_at,pl.order_id,i.placement_id FOR SHARE OF h"
		arg = org
	} else {
		query += "h.anchor_id=ANY($1::uuid[]) AND h.closed_at IS NOT NULL ORDER BY h.starts_at,pl.order_id,i.placement_id"
		arg = anchors
	}
	rows, err := db.Conn(ctx, s.pool).Query(ctx, query, arg)
	if err != nil {
		return nil, s.fail(ctx, "period_breakdowns", err)
	}
	defer rows.Close()
	for rows.Next() {
		var anchor uuid.UUID
		var month string
		var line domain.PeriodAmount
		if err := rows.Scan(&anchor, &month, &line.PlacementID, &line.Amount, &line.OrderNumber, &line.ChannelTitle); err != nil {
			return nil, err
		}
		period := out[anchor]
		period.Month = month
		period.Items = append(period.Items, line)
		out[anchor] = period
	}
	return out, rows.Err()
}

func (s *Store) ReservedPeriod(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	var period uuid.UUID
	err := db.Conn(ctx, s.pool).QueryRow(ctx, `SELECT period_id FROM payout_period_item WHERE placement_id=$1`, id).Scan(&period)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return period, err
}

// Accumulate shares the placement acceptance transaction. The header lock also
// serializes a final acceptance near midnight with the period closer.
func (s *Store) Accumulate(ctx context.Context, b domain.Period, line domain.PeriodLine) (uuid.UUID, bool, error) {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return uuid.Nil, false, domain.ErrInvalidPayoutState
	}
	facts, err := json.Marshal(line.Facts)
	if err != nil {
		return uuid.Nil, false, err
	}
	_, err = conn.Exec(ctx, `INSERT INTO payout_period(id,organization_id,anchor_id,starts_at,ends_at,allow_automatic)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(organization_id,starts_at) DO NOTHING`, b.ID, b.OrganizationID, line.PlacementID, b.Start, b.End, b.AllowAutomatic)
	if err != nil {
		return uuid.Nil, false, err
	}
	var id uuid.UUID
	var closed bool
	err = conn.QueryRow(ctx, `SELECT id,closed_at IS NOT NULL FROM payout_period
 WHERE organization_id=$1 AND starts_at=$2 FOR UPDATE`, b.OrganizationID, b.Start).Scan(&id, &closed)
	if err != nil {
		return uuid.Nil, false, err
	}
	if closed {
		return uuid.Nil, false, domain.ErrInvalidPayoutState
	}
	_, err = conn.Exec(ctx, `INSERT INTO payout_period_item(period_id,placement_id,amount,accepted_at,facts)
 VALUES($1,$2,$3,$4,$5)`, id, line.PlacementID, line.Amount, line.AcceptedAt, facts)
	return id, id == b.ID, err
}

func (s *Store) LoadPeriod(ctx context.Context, id uuid.UUID, lock bool) (domain.Period, error) {
	conn := db.Conn(ctx, s.pool)
	var b domain.Period
	query := `SELECT id,organization_id,anchor_id,starts_at,ends_at,closed_at IS NOT NULL,allow_automatic
 FROM payout_period WHERE id=$1`
	if lock {
		if _, ok := tx.FromContext(ctx); !ok {
			return b, domain.ErrInvalidPayoutState
		}
		query += " FOR UPDATE"
	}
	err := conn.QueryRow(ctx, query, id).Scan(&b.ID, &b.OrganizationID, &b.Anchor, &b.Start, &b.End, &b.Closed, &b.AllowAutomatic)
	if err != nil {
		return b, s.fail(ctx, "load_period", err)
	}
	rows, err := conn.Query(ctx, `SELECT i.placement_id,i.amount,i.accepted_at,i.facts
 FROM payout_period_item i JOIN placement pl ON pl.id=i.placement_id
 WHERE i.period_id=$1 ORDER BY pl.order_id,i.placement_id LIMIT 1001`, id)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var line domain.PeriodLine
		var raw []byte
		if err := rows.Scan(&line.PlacementID, &line.Amount, &line.AcceptedAt, &raw); err != nil {
			return b, err
		}
		if err := json.Unmarshal(raw, &line.Facts); err != nil {
			return b, err
		}
		b.Lines = append(b.Lines, line)
	}
	return b, rows.Err()
}

func (s *Store) PeriodForAnchor(ctx context.Context, anchor uuid.UUID) (domain.Period, error) {
	var id uuid.UUID
	err := db.Conn(ctx, s.pool).QueryRow(ctx, `SELECT id FROM payout_period WHERE anchor_id=$1 AND closed_at IS NOT NULL`, anchor).Scan(&id)
	if err != nil {
		return domain.Period{}, s.fail(ctx, "period_for_anchor", err)
	}
	return s.LoadPeriod(ctx, id, false)
}

func (s *Store) SealPeriod(ctx context.Context, id uuid.UUID, at time.Time) error {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return domain.ErrInvalidPayoutState
	}
	n, err := conn.Exec(ctx, `UPDATE payout_period SET closed_at=$2 WHERE id=$1 AND closed_at IS NULL AND ends_at<=$2`, id, at)
	if err != nil {
		return err
	}
	if n.RowsAffected() != 1 {
		return domain.ErrInvalidPayoutState
	}
	return nil
}
