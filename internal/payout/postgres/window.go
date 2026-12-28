package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/tx"
)

// Serialize creation of the first header with early closure for one payee.
func (s *Store) LockPeriods(ctx context.Context, org uuid.UUID) error {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return domain.ErrInvalidPayoutState
	}
	_, err := conn.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,128))`, org.String())
	return err
}

// An existing planned boundary survives both rule changes and early seals.
// At the transition the first new window may be shorter than a full cycle.
func (s *Store) Window(ctx context.Context, org uuid.UUID, at time.Time) (time.Time, time.Time, error) {
	var previous, planned, transition *time.Time
	var rule string
	conn := db.Conn(ctx, s.pool)
	if at.IsZero() {
		if err := conn.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
			return at, at, err
		}
	}
	err := conn.QueryRow(ctx, `SELECT CASE WHEN o.transition_at>$2 THEN o.previous_calendar WHEN o.monthly IS NULL AND d.transition_at>$2 THEN d.previous_calendar WHEN o.monthly IS NULL THEN d.calendar ELSE o.calendar END,
 GREATEST(CASE WHEN o.transition_at<=$2 THEN o.transition_at END,CASE WHEN o.monthly IS NULL AND d.transition_at<=$2 THEN d.transition_at END),
 (SELECT max(ends_at) FROM payout_period WHERE organization_id=$1 AND ends_at<=$2),
 (SELECT max(planned_end) FROM payout_period WHERE organization_id=$1 AND starts_at<=$2 AND planned_end>$2)
 FROM payout_schedule_default d LEFT JOIN payout_schedule_org o ON o.organization_id=$1 WHERE d.singleton`, org, at).Scan(&rule, &transition, &previous, &planned)
	if err != nil {
		return at, at, err
	}
	var a, b time.Time
	err = conn.QueryRow(ctx, `SELECT starts_at,ends_at FROM payout_period WHERE organization_id=$1 AND starts_at<=$2 AND ends_at>$2`, org, at).Scan(&a, &b)
	if err == nil {
		return a, b, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return a, b, err
	}
	if previous != nil && planned != nil {
		return *previous, *planned, nil
	}
	a, b, err = domain.Window(rule, at)
	if transition != nil && transition.After(a) {
		a = *transition
	}
	if previous != nil && previous.After(a) {
		a = *previous
	}
	return a, b, err
}
