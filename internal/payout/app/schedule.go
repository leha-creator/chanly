package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/ids"
)

func (s *Service) scheduleAtAcceptance(ctx context.Context, r PayoutRequest) (bool, error) {
	store, ok := s.Store.(domain.ScheduleStore)
	if !ok {
		return false, nil
	}
	return store.ScheduleForAcceptance(ctx, r.BloggerOrgID, r.PlacementID, r.AcceptedAt)
}

func (s *Service) canGroup() bool {
	return s.Config.ProviderEnabled && s.Config.ProviderScope != nil && s.Config.ActTemplates != nil && s.Config.AgreementTemplate != nil && s.ActSource != nil
}

func (s *Service) PayoutSchedule(ctx context.Context, scope domain.ScheduleScope) (domain.Schedule, error) {
	store, ok := s.Store.(domain.ScheduleStore)
	if !ok {
		return domain.Schedule{}, domain.ErrUnsupported
	}
	if scope.OrganizationID != uuid.Nil && scope.PlacementID != uuid.Nil {
		return domain.Schedule{}, domain.ErrInvalidPayout
	}
	state, err := store.Schedule(ctx, scope)
	if err == nil && state.Monthly && state.Calendar != "" && state.Transition == nil {
		_, end, calcErr := domain.Window(state.Calendar, s.Clock.Now())
		if calcErr != nil {
			return state, calcErr
		}
		state.Transition = &end
	}
	state.Available = state.Bank || s.canGroup()
	return state, err
}

func (s *Service) ChangeSchedule(ctx context.Context, admin uuid.UUID, scope domain.ScheduleScope, mode string, revision int64, period uuid.UUID, reason string) error {
	return s.SetSchedule(ctx, admin, scope, mode, revision, period, reason, "monthly")
}

func (s *Service) SetSchedule(ctx context.Context, admin uuid.UUID, scope domain.ScheduleScope, mode string, revision int64, period uuid.UUID, reason, calendar string) error {
	if calendar == "" {
		calendar = "monthly"
	}
	if _, _, err := domain.Window(calendar, time.Now()); err != nil || len(calendar) > 120 || (calendar != "monthly" && mode != domain.ScheduleMonthly) {
		return domain.ErrInvalidPayout
	}
	reason = strings.TrimSpace(reason)
	if !validDecision(admin, reason) || utf8.RuneCountInString(reason) > 500 || revision < 1 || !scope.Allows(mode) {
		return domain.ErrInvalidPayout
	}
	store, ok := s.Store.(domain.ScheduleStore)
	if !ok {
		return domain.ErrUnsupported
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := store.LockSchedule(ctx, scope, revision); err != nil {
			return err
		}
		before, err := s.PayoutSchedule(ctx, scope)
		if err != nil {
			return err
		}
		if before.Locked || before.PeriodID != period || (before.Mode == mode && (mode != domain.ScheduleMonthly || calendar == before.Calendar)) {
			return domain.ErrInvalidPayoutState
		}
		if period != uuid.Nil && mode != domain.ScheduleIndividual {
			return domain.ErrInvalidPayoutState
		}
		if (mode == domain.ScheduleMonthly || (mode == domain.ScheduleInherit && before.InheritedMonthly)) && !before.Bank && !s.canGroup() {
			return domain.ErrProviderDisabled
		}

		data := map[string]any{"admin_id": admin, "calendar": calendar, "previous_calendar": before.Calendar, "previous_mode": before.Mode, "mode": mode, "revision": revision + 1, "previous_monthly": before.Monthly}
		entry := audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.schedule", ObjectType: "payout", ObjectID: "registry", Reason: &reason, Data: data}
		if before.OrganizationID != uuid.Nil {
			entry.OrganizationID = &before.OrganizationID
			entry.ObjectType = "organization"
			entry.ObjectID = before.OrganizationID.String()
		}
		if scope.PlacementID != uuid.Nil {
			entry.ObjectType = "placement"
			entry.ObjectID = scope.PlacementID.String()
		}
		if period != uuid.Nil {
			id, err := s.separateAccrual(ctx, store, before, scope.PlacementID)
			if err != nil {
				return err
			}
			data["period_id"] = period
			data["payout_id"] = id
			data["amount"] = before.Amount
		}
		var previous *string
		var transition *time.Time
		if scope.PlacementID == uuid.Nil && (before.Monthly || before.PreviousCalendar != nil) {
			previous = &before.Calendar
			if before.PreviousCalendar != nil && before.Transition != nil && s.Clock.Now().Before(*before.Transition) {
				previous = before.PreviousCalendar
			}
			transition = before.Transition
			data["effective_at"] = transition
		}
		if err := store.WriteSchedule(ctx, scope, mode, calendar, previous, transition); err != nil {
			return err
		}
		return s.Audit.Record(ctx, entry)
	})
}

// A detached line has already been accepted and posted to the ledger. Only
// create a reviewed payout, never replay the acceptance or its accounting.
func (s *Service) separateAccrual(ctx context.Context, store domain.ScheduleStore, old domain.Schedule, id uuid.UUID) (uuid.UUID, error) {
	info, err := s.Placements.Info(ctx, id)
	if err != nil {
		return uuid.Nil, err
	}
	if info.Status != domain.PlacementStatusAccepted || info.BloggerOrgID != old.OrganizationID || info.PayoutAmount != old.Amount {
		return uuid.Nil, domain.ErrPlacementState
	}
	payee, err := s.Organizations.ForPayout(ctx, old.OrganizationID)
	if err != nil {
		return uuid.Nil, err
	}
	method := domain.MethodFor(payee.LegalType)
	var contractor uuid.UUID
	if method == domain.MethodRocketwork {
		c, err := s.Store.ContractorByOrg(ctx, old.OrganizationID, false)
		if err != nil {
			return uuid.Nil, err
		}
		contractor = c.ID
	}
	p, err := domain.NewPayout(ids.New(), id, old.OrganizationID, method, contractor, old.Amount, s.Clock.Now())
	if err != nil {
		return uuid.Nil, err
	}
	if err = store.DetachPeriodItem(ctx, old.PeriodID, id); err != nil {
		return uuid.Nil, err
	}
	return s.insertIndividual(ctx, p, payee.LegalType == domain.SelfEmployed, true)
}
