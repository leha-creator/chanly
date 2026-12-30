package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/clock"
	"github.com/leha-creator/chanly/internal/platform/job"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/internal/platform/money"
)

type monthlyStore struct {
	domain.Store
	domain.Organizations
	domain.WorkflowStore
	domain.PeriodStore
	b        domain.Period
	attempts []domain.Payout
	manual   bool
	workflow domain.Workflow
}

func (m *monthlyStore) LoadPeriod(context.Context, uuid.UUID, bool) (domain.Period, error) {
	return m.b, nil
}
func (m *monthlyStore) PeriodForAnchor(context.Context, uuid.UUID) (domain.Period, error) {
	return m.b, nil
}
func (m *monthlyStore) SealPeriod(context.Context, uuid.UUID, time.Time, string) error {
	m.b.Closed = true
	return nil
}
func (m *monthlyStore) ContractorByOrg(context.Context, uuid.UUID, bool) (domain.Contractor, error) {
	return domain.Contractor{ID: uuid.New()}, nil
}
func (m *monthlyStore) InsertPayout(_ context.Context, p domain.Payout) error {
	m.attempts = append(m.attempts, p)
	return nil
}
func (m *monthlyStore) ManualReview(context.Context, uuid.UUID) (bool, error) { return m.manual, nil }
func (m *monthlyStore) EnableManualReview(context.Context, uuid.UUID) error {
	m.manual = true
	return nil
}
func (m *monthlyStore) ExecutorBinding(context.Context, domain.ProviderScope, uuid.UUID) (domain.ExecutorBinding, error) {
	return domain.ExecutorBinding{ExecutorID: 12, EmploymentKind: "selfemployed"}, nil
}
func (m *monthlyStore) PendingActNotices(context.Context, domain.ProviderScope) ([]uuid.UUID, error) {
	return nil, nil
}
func (m *monthlyStore) PrepareWorkflow(_ context.Context, w domain.Workflow) (domain.Workflow, error) {
	m.workflow = w
	return w, nil
}
func (m *monthlyStore) SucceededSum(context.Context, uuid.UUID, time.Time, time.Time) (money.Kopecks, error) {
	return 0, nil
}

func (m *monthlyStore) ForPayout(_ context.Context, id uuid.UUID) (domain.Payee, error) {
	return domain.Payee{OrganizationID: id, LegalType: domain.SelfEmployed}, nil
}

type monthlyPorts struct {
	domain.Placements
	domain.Ledger
	job.Scheduler
	lines     map[uuid.UUID]domain.PlacementInfo
	scheduled []job.Job
	postings  []domain.Payout
	paid      map[uuid.UUID]uuid.UUID
}

func (m *monthlyPorts) InTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}
func (m *monthlyPorts) Enqueue(_ context.Context, jobs ...job.Job) error {
	m.scheduled = append(m.scheduled, jobs...)
	return nil
}
func (m *monthlyPorts) Info(_ context.Context, id uuid.UUID) (domain.PlacementInfo, error) {
	return m.lines[id], nil
}
func (m *monthlyPorts) MarkPaid(_ context.Context, id, payoutID uuid.UUID) error {
	m.paid[id] = payoutID
	return nil
}
func (m *monthlyPorts) Payout(_ context.Context, p domain.Payout) error {
	m.postings = append(m.postings, p)
	return nil
}

type priorPayoutStore struct {
	monthlyStore
	prior domain.Payout
}

func (m *priorPayoutStore) LatestPayout(context.Context, uuid.UUID, bool) (domain.Payout, error) {
	return m.prior, nil
}

func (m *priorPayoutStore) ReservedPeriod(context.Context, uuid.UUID) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func TestPeriodKeepsIndividualPayoutOnReplay(t *testing.T) {
	for _, status := range []domain.Status{domain.StatusCreated, domain.StatusSent, domain.StatusSucceeded, domain.StatusFailed} {
		t.Run(string(status), func(t *testing.T) {
			org := uuid.New()
			req := PayoutRequest{PlacementID: uuid.New(), BloggerOrgID: org, Amount: 10000, AcceptedAt: time.Now()}
			store := &priorPayoutStore{prior: domain.Payout{
				ID: uuid.New(), PlacementID: req.PlacementID, BloggerOrganizationID: org,
				Method: domain.MethodRocketwork, Status: status, Amount: req.Amount, Attempt: 1,
			}}
			store.manual = true
			ports := &monthlyPorts{}
			svc := New(Deps{Log: logx.Discard(), Store: store, Organizations: store, Jobs: ports})
			id, err := svc.Create(context.Background(), req)
			if err != nil || id != store.prior.ID || len(store.attempts) != 0 || len(ports.scheduled) != 0 {
				t.Fatalf("replayed acceptance: id=%v err=%v attempts=%d jobs=%d", id, err, len(store.attempts), len(ports.scheduled))
			}
		})
	}
}

func TestPeriodCloseAndSettlementWithoutTransport(t *testing.T) {
	ctx := context.Background()
	accepted := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	from, to := domain.MonthWindow(accepted)
	org := uuid.New()
	store := &monthlyStore{b: domain.Period{ID: uuid.New(), OrganizationID: org, Start: from, End: to}}
	ports := &monthlyPorts{lines: map[uuid.UUID]domain.PlacementInfo{}, paid: map[uuid.UUID]uuid.UUID{}}
	for i, amount := range []money.Kopecks{1299, 2301, 400} {
		id := uuid.New()
		facts := domain.ActData{OrganizationID: org, LegalType: domain.SelfEmployed, TaxRegime: "npd", OfferAcceptedAt: accepted.Add(-72 * time.Hour), OrderNumber: 77, PublicationURL: "https://max.ru/published/77", TopHours: 1, DurationHours: 24, PublishedAt: accepted.Add(-25 * time.Hour), RemovedAt: accepted.Add(-time.Hour)}
		facts.OrderNumber += int64(i)
		store.b.Lines = append(store.b.Lines, domain.PeriodLine{PlacementID: id, AcceptedAt: accepted, Amount: amount, Facts: facts})
		ports.lines[id] = domain.PlacementInfo{ID: id, BloggerOrgID: org, Status: domain.PlacementStatusAccepted, PayoutAmount: amount}
	}
	store.b.Anchor = store.b.Lines[0].PlacementID
	clk := clock.NewManual(to.Add(-time.Second))
	svc := New(Deps{Log: logx.Discard(), Clock: clk, Store: store, Organizations: store, Jobs: ports, Tx: ports, Ledger: ports, Placements: ports, Config: Config{
		MonthlyOrgs: []string{org.String()}, ProviderEnabled: true, MonthlyAutomatic: true, ProviderScope: &domain.ProviderScope{Environment: "local-emulator", Account: "synthetic"},
		ActTemplates: &domain.ActTemplates{SelfEmployed: "Акт СМЗ", Entrepreneur: "Акт ИП", EntrepreneurNPD: "Акт ИП на НПД"}, AgreementTemplate: &domain.AgreementTerms{Currency: "RUB", Title: "Synthetic placement", Description: "Synthetic service", SignatureForm: "manual", DocumentNumber: "synthetic-1", DocumentDate: "2026-11-09", ActRequired: true, TaxRetention: false, MaxCommission: 100},
	}})
	if svc.automaticPilot(uuid.New()) || !svc.automaticPilot(org) {
		t.Fatal("organization opt-in mismatch")
	}
	if err := svc.ClosePeriod(ctx, store.b.ID); err == nil || store.b.Closed {
		t.Fatal("closed early")
	}
	clk.Set(to)
	last := store.b.Lines[2].PlacementID
	original := ports.lines[last]
	invalid := original
	invalid.PayoutAmount++
	ports.lines[last] = invalid
	if err := svc.ClosePeriod(ctx, store.b.ID); !errors.Is(err, domain.ErrPlacementState) || store.b.Closed || len(store.attempts) != 0 {
		t.Fatal("changed line accepted", err)
	}
	ports.lines[last] = original
	for i := 0; i < 2; i++ {
		if err := svc.ClosePeriod(ctx, store.b.ID); err != nil {
			t.Fatal(err)
		}
	}
	// The period opened under manual policy. Switching the worker to automatic
	// after acceptance must still require review.
	if !store.manual || len(store.attempts) != 1 || len(ports.scheduled) != 1 || ports.scheduled[0].Kind != KindSendPayout {
		t.Fatal("duplicate send or missing manual review")
	}
	p := store.attempts[0]
	if p.Amount != 4000 || store.workflow.PayoutID != p.ID || store.workflow.Terms.Variables == nil || len(store.workflow.Terms.Variables.Table) != 3 {
		t.Fatal("missing period act")
	}
	ports.lines[last] = invalid
	if err := svc.settlePlacements(ctx, p); !errors.Is(err, domain.ErrPlacementState) || len(ports.postings) != 0 || len(ports.paid) != 0 {
		t.Fatal("settled incomplete batch", err)
	}
	ports.lines[last] = original
	if err := svc.settlePlacements(ctx, p); err != nil {
		t.Fatal(err)
	}
	if len(ports.postings) != 1 || ports.postings[0].Amount != p.Amount || ports.postings[0].PlacementID != uuid.Nil || len(ports.paid) != 3 {
		t.Fatal("incorrect settlement")
	}
	for id := range ports.lines {
		if ports.paid[id] != p.ID {
			t.Fatal("placement missing", id)
		}
	}
}
