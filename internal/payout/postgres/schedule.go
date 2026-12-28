package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/tx"
)

var _ domain.ScheduleStore = (*Store)(nil)

// The placement lock is held by the acceptance transaction. One snapshot
// decides routing, including both inherited settings and the line exception.
func (s *Store) ScheduleForAcceptance(ctx context.Context, org, placement uuid.UUID, at time.Time) (bool, error) {
	var monthly bool
	err := db.Conn(ctx, s.pool).QueryRow(ctx, `SELECT (coalesce(o.monthly,d.monthly) OR coalesce(o.transition_at>$3,false) OR (o.monthly IS NULL AND coalesce(d.transition_at>$3,false)) OR EXISTS(SELECT FROM payout_period WHERE organization_id=$1 AND starts_at<=$3 AND planned_end>$3)) AND NOT coalesce(x.separate,false)
 FROM payout_schedule_default d
 LEFT JOIN payout_schedule_org o ON o.organization_id=$1
 LEFT JOIN payout_schedule_exclusion x ON x.placement_id=$2
 WHERE d.singleton FOR SHARE OF d`, org, placement, at).Scan(&monthly)
	return monthly, err
}

func (s *Store) Schedule(ctx context.Context, scope domain.ScheduleScope) (domain.Schedule, error) {
	var a domain.Schedule
	var monthly, override, separate, bank, locked, closed bool
	var period uuid.UUID
	err := db.Conn(ctx, s.pool).QueryRow(ctx, `SELECT CASE WHEN o.monthly IS NULL THEN d.calendar ELSE o.calendar END,
 CASE WHEN o.transition_at>clock_timestamp() THEN o.previous_calendar WHEN o.monthly IS NULL AND d.transition_at>clock_timestamp() THEN d.previous_calendar END,
 coalesce((SELECT max(planned_end) FROM payout_period WHERE organization_id=org.id AND planned_end>clock_timestamp()),
 CASE WHEN o.transition_at>clock_timestamp() THEN o.transition_at WHEN o.monthly IS NULL AND d.transition_at>clock_timestamp() THEN d.transition_at END),
 d.revision,d.monthly,coalesce(o.monthly,d.monthly),
 o.monthly IS NOT NULL,coalesce(x.separate,false),coalesce(org.id,$3::uuid),
 coalesce(org.name,''),
 CASE WHEN $1=$3 AND $2=$3 THEN (SELECT count(*) FROM payout_schedule_org WHERE monthly IS NOT NULL) ELSE 0 END,
 coalesce(org.legal_type='legal_entity',false),
 coalesce(h.id,$3::uuid),coalesce(i.amount,0),
 coalesce(h.closed_at IS NOT NULL OR h.ends_at<=clock_timestamp(),false),
 coalesce(pl.status IN ('accepted','paid','declined','expired','cancelled','failed','refunded'),false)
 OR EXISTS(SELECT 1 FROM payout WHERE placement_id=pl.id)
 FROM payout_schedule_default d
 LEFT JOIN placement pl ON pl.id=$2
 LEFT JOIN organization org ON org.id=coalesce(pl.blogger_organization_id,$1)
 LEFT JOIN blogger_profile bp ON bp.organization_id=org.id
 LEFT JOIN payout_schedule_org o ON o.organization_id=org.id
 LEFT JOIN payout_schedule_exclusion x ON x.placement_id=pl.id
 LEFT JOIN payout_period_item i ON i.placement_id=pl.id
 LEFT JOIN payout_period h ON h.id=i.period_id
 WHERE d.singleton AND ($2=$3 OR pl.id IS NOT NULL)
 AND (($1=$3 AND $2=$3) OR (bp.organization_id IS NOT NULL AND NOT org.is_platform))`,
		scope.OrganizationID, scope.PlacementID, uuid.Nil).Scan(&a.Calendar, &a.PreviousCalendar, &a.Transition, &a.Revision, &monthly, &a.InheritedMonthly, &override, &separate, &a.OrganizationID, &a.OrganizationName, &a.Overrides, &bank, &period, &a.Amount, &closed, &locked)
	if err != nil {
		return a, s.fail(ctx, "get_payout_schedule", err)
	}
	a.Bank = bank
	a.Mode = domain.ScheduleInherit
	switch {
	case scope.PlacementID != uuid.Nil:
		a.Monthly = a.InheritedMonthly && !separate
		a.Locked = locked
		if separate {
			a.Mode = domain.ScheduleIndividual
		}
		if period != uuid.Nil {
			a.Monthly = true
			a.Locked = closed
			if !closed {
				a.PeriodID = period
			}
		} else if locked {
			a.Monthly = false
		}
	case scope.OrganizationID != uuid.Nil:
		a.Monthly = a.InheritedMonthly
		a.InheritedMonthly = monthly
		a.Locked = false
		if override {
			a.Mode = domain.ScheduleMode(a.Monthly)
		}
	default:
		a.Monthly = monthly
		a.Mode = domain.ScheduleMode(monthly)
	}
	return a, nil
}

// Lock the registry revision before reading the decision and the placement
// before checking membership. Normal placement acceptance never writes settings.
func (s *Store) LockSchedule(ctx context.Context, scope domain.ScheduleScope, revision int64) error {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return domain.ErrInvalidPayoutState
	}
	n, err := conn.Exec(ctx, `UPDATE payout_schedule_default SET revision=revision+1 WHERE singleton AND revision=$1`, revision)
	if err != nil {
		return err
	}
	if n.RowsAffected() != 1 {
		return domain.ErrInvalidPayoutState
	}
	if scope.PlacementID != uuid.Nil {
		var id uuid.UUID
		if err := conn.QueryRow(ctx, `SELECT id FROM placement WHERE id=$1 FOR UPDATE`, scope.PlacementID).Scan(&id); err != nil {
			return s.fail(ctx, "lock_schedule_placement", err)
		}
	}
	return nil
}

func (s *Store) WriteSchedule(ctx context.Context, scope domain.ScheduleScope, mode, calendar string, previous *string, transition *time.Time) error {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return domain.ErrInvalidPayoutState
	}
	switch {
	case scope.PlacementID != uuid.Nil:
		_, err := conn.Exec(ctx, `INSERT INTO payout_schedule_exclusion(placement_id,separate) VALUES ($1,$2)
 ON CONFLICT(placement_id) DO UPDATE SET separate=excluded.separate`, scope.PlacementID, mode == domain.ScheduleIndividual)
		return err
	case scope.OrganizationID != uuid.Nil:
		_, err := conn.Exec(ctx, `INSERT INTO payout_schedule_org(organization_id,monthly,calendar,previous_calendar,transition_at) VALUES ($1,NULLIF($2::text,'inherit')='monthly',$3,$4,$5)
 ON CONFLICT(organization_id) DO UPDATE SET monthly=excluded.monthly,calendar=excluded.calendar,previous_calendar=excluded.previous_calendar,transition_at=excluded.transition_at`, scope.OrganizationID, mode, calendar, previous, transition)
		return err
	default:
		_, err := conn.Exec(ctx, `UPDATE payout_schedule_default SET monthly=$1,calendar=$2,previous_calendar=$3,transition_at=$4 WHERE singleton`, mode == domain.ScheduleMonthly, calendar, previous, transition)
		return err
	}
}

func (s *Store) DetachPeriodItem(ctx context.Context, period, id uuid.UUID) error {
	conn, ok := tx.FromContext(ctx)
	if !ok {
		return domain.ErrInvalidPayoutState
	}
	var detached bool
	if err := conn.QueryRow(ctx, `SELECT detach_open_payout_item($1,$2)`, period, id).Scan(&detached); err != nil {
		return err
	}
	if !detached {
		return domain.ErrInvalidPayoutState
	}
	return nil
}
