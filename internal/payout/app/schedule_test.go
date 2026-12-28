package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/clock"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

type scheduleFake struct {
	monthlyStore
	domain.ScheduleStore
	state             domain.Schedule
	detached, changed bool
}

func (m *scheduleFake) Schedule(_ context.Context, _ domain.ScheduleScope) (domain.Schedule, error) {
	return m.state, nil
}
func (m *scheduleFake) LockSchedule(_ context.Context, _ domain.ScheduleScope, r int64) error {
	if m.state.Revision != r {
		return domain.ErrInvalidPayoutState
	}
	return nil
}
func (m *scheduleFake) WriteSchedule(_ context.Context, _ domain.ScheduleScope, mode, _ string, _ *string, _ *time.Time) error {
	m.changed = true
	m.state.Revision++
	m.state.Mode = mode
	return nil
}
func (m *scheduleFake) DetachPeriodItem(_ context.Context, period, id uuid.UUID) error {
	if m.detached || period != m.state.PeriodID || id == uuid.Nil {
		return domain.ErrInvalidPayoutState
	}
	m.detached = true
	return nil
}

type scheduleAudit struct{ entries []audit.Entry }

func (a *scheduleAudit) Record(_ context.Context, e audit.Entry) error {
	a.entries = append(a.entries, e)
	return nil
}

func TestScheduleSeparateOnceAndReviewBeforeSend(t *testing.T) {
	ctx := context.Background()
	id, org, admin, batch := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	scope := domain.ScheduleScope{PlacementID: id}
	store := &scheduleFake{state: domain.Schedule{Monthly: true, Mode: domain.ScheduleInherit, OrganizationID: org, PeriodID: batch, Amount: 500000, Revision: 7}}
	ports := &monthlyPorts{lines: map[uuid.UUID]domain.PlacementInfo{id: {ID: id, BloggerOrgID: org, Status: domain.PlacementStatusAccepted, PayoutAmount: store.state.Amount}}}
	history := &scheduleAudit{}
	svc := New(Deps{Log: logx.Discard(), Clock: clock.NewManual(time.Now()), Store: store, Organizations: store, Jobs: ports, Tx: ports, Ledger: ports, Placements: ports, Audit: history})
	change := func(rev int64, period uuid.UUID, mode string) error {
		return svc.ChangeSchedule(ctx, admin, scope, mode, rev, period, "оплатить эту публикацию отдельно")
	}
	for _, c := range []struct {
		revision int64
		period   uuid.UUID
		mode     string
	}{
		{6, batch, domain.ScheduleIndividual}, {7, uuid.Nil, domain.ScheduleIndividual}, {7, uuid.New(), domain.ScheduleIndividual}, {7, batch, domain.ScheduleMonthly}} {
		if err := change(c.revision, c.period, c.mode); err == nil {
			t.Fatal("invalid confirmation accepted")
		}
	}
	store.state.Locked = true
	if err := change(7, batch, domain.ScheduleIndividual); err == nil {
		t.Fatal("closed month changed")
	}
	store.state.Locked = false
	if store.changed || store.detached || len(store.attempts) != 0 || len(ports.scheduled) != 0 || len(history.entries) != 0 {
		t.Fatal("invalid decision had side effects")
	}
	if err := change(7, batch, domain.ScheduleIndividual); err != nil {
		t.Fatal(err)
	}
	if !store.manual || !store.detached || store.state.Mode != domain.ScheduleIndividual || len(store.attempts) != 1 || len(ports.scheduled) != 1 || len(history.entries) != 1 {
		t.Fatal("split must create exactly one reviewed payout and audit entry")
	}
	p := store.attempts[0]
	if p.ID == batch || p.PlacementID != id || p.Amount != store.state.Amount || p.IsPeriod() || ports.scheduled[0].DedupeKey != SendKey(p.ID) || len(ports.postings) != 0 || len(ports.paid) != 0 {
		t.Fatal("split replayed ledger or paid wrong line")
	}
	if err := change(7, batch, domain.ScheduleIndividual); !errors.Is(err, domain.ErrInvalidPayoutState) || len(store.attempts) != 1 {
		t.Fatal("duplicate split")
	}
}

func TestScheduleScopeAndReadiness(t *testing.T) {
	ctx := context.Background()
	org, placement := uuid.New(), uuid.New()
	for _, c := range []struct {
		scope   domain.ScheduleScope
		mode    string
		allowed bool
	}{
		{domain.ScheduleScope{}, domain.ScheduleInherit, false},
		{domain.ScheduleScope{}, domain.ScheduleMonthly, true},
		{domain.ScheduleScope{OrganizationID: org}, domain.ScheduleInherit, true},
		{domain.ScheduleScope{OrganizationID: org}, domain.ScheduleIndividual, true},
		{domain.ScheduleScope{PlacementID: placement}, domain.ScheduleMonthly, false},
		{domain.ScheduleScope{PlacementID: placement}, domain.ScheduleIndividual, true},
		{domain.ScheduleScope{PlacementID: placement, OrganizationID: org}, domain.ScheduleIndividual, false},
		{domain.ScheduleScope{}, "true", false},
	} {
		if c.scope.Allows(c.mode) != c.allowed {
			t.Fatal(c)
		}
	}
	store := &scheduleFake{state: domain.Schedule{Mode: domain.ScheduleIndividual, Revision: 1}}
	ports := &monthlyPorts{}
	svc := New(Deps{Log: logx.Discard(), Store: store, Tx: ports})
	err := svc.ChangeSchedule(ctx, uuid.New(), domain.ScheduleScope{}, domain.ScheduleMonthly, 1, uuid.Nil, "тест включения без шаблонов")
	if !errors.Is(err, domain.ErrProviderDisabled) || store.changed {
		t.Fatalf("missing configuration: %v", err)
	}
}
