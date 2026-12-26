package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	ledgerdomain "github.com/leha-creator/chanly/internal/ledger/domain"
	"github.com/leha-creator/chanly/internal/ledger/ledgertest"
	"github.com/leha-creator/chanly/internal/payout/app"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func TestPeriodWorkflowSingleDealAndAtomicSettlement(t *testing.T) {
	ctx := context.Background()
	e, provider, initial := workflowEnv(t)
	org := initial.BloggerOrganizationID
	if err := e.svc.EnableManualPayout(ctx, initial.ID, e.admin, "ручное согласование до перехода на выплаты за период"); err != nil {
		t.Fatal(err)
	}
	e.svc.Config.MonthlyOrgs = []string{org.String()}
	e.svc.Config.MonthlyAutomatic = true
	e.svc.Config.AgreementTemplate = &domain.AgreementTerms{Currency: "RUB", Title: "Synthetic placement", Description: "Synthetic service", SignatureForm: "manual", DocumentNumber: "synthetic-1", DocumentDate: "2026-11-09", ActRequired: true, TaxRetention: false, MaxCommission: 100}
	e.svc.Config.ActTemplates = &domain.ActTemplates{SelfEmployed: "Акт СМЗ", Entrepreneur: "Акт ИП", EntrepreneurNPD: "Акт ИП на НПД"}
	e.svc.ActSource = payoutActSource(func(ctx context.Context, po domain.Payout) (domain.ActData, error) {
		data := domain.ActData{OrganizationID: po.BloggerOrganizationID, LegalType: domain.SelfEmployed, TaxRegime: "npd", OfferAcceptedAt: po.CreatedAt.Add(-72 * time.Hour), OrderNumber: 77, PublicationURL: "https://max.ru/published/77", TopHours: 1, DurationHours: 24, PublishedAt: po.CreatedAt.Add(-25 * time.Hour), RemovedAt: po.CreatedAt.Add(-time.Hour)}
		return data, nil
	})
	accept := func(amount money.Kopecks) (periodID uuid.UUID) {
		e.t.Helper()
		p := ledgertest.NewPlacement(e.t, e.d.Pool, e.advertiser, amount)
		e.placements.set(domain.PlacementInfo{ID: p.ID, Status: domain.PlacementStatusAccepted, BloggerOrgID: org, PayoutAmount: amount})
		if _, err := e.d.Pool.Exec(ctx, `UPDATE placement SET blogger_organization_id=$2,status='accepted',payout_amount=$3,performance_share=10000,fee_charged=total_amount-$3,refund_amount=0,status_changed_at=$4 WHERE id=$1`, p.ID, org, amount, e.clk.Now()); err != nil {
			t.Fatal(err)
		}
		err := e.tx.InTx(context.Background(), func(ctx context.Context) error {
			if _, err := e.ledger.Post(ctx, ledgerdomain.NewManual("payable:"+p.ID.String(),
				[]ledgerdomain.Posting{{Debit: ledgerdomain.Bank(), Credit: ledgerdomain.BloggerPayable(org), Amount: amount}},
				e.admin, "начисление в тесте")); err != nil {
				return err
			}
			var err error
			periodID, err = e.svc.Create(ctx, app.PayoutRequest{PlacementID: p.ID, BloggerOrgID: org, Amount: amount, AcceptedAt: e.clk.Now()})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return periodID
	}
	id := accept(12300)
	if err := e.tx.InTx(ctx, func(ctx context.Context) error {
		got, err := e.svc.Create(ctx, app.PayoutRequest{PlacementID: initial.PlacementID, BloggerOrgID: org, Amount: initial.Amount, AcceptedAt: e.clk.Now()})
		if err == nil && got != initial.ID {
			t.Errorf("expected individual payout %v, got %v", initial.ID, got)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if second := accept(9876); second != id {
		t.Fatal("different periods")
	}
	if e.count("SELECT count(*) FROM job WHERE kind=$1 AND payload->>'payout_id'=$2", app.KindClosePeriod, id.String()) != 1 {
		t.Fatal("expected one close job")
	}
	if e.jobs(app.SendKey(id)) != 0 || e.count("SELECT count(*) FROM payout WHERE id=$1", id) != 0 {
		t.Fatal("paid before cutoff")
	}
	summary, err := e.svc.Summary(ctx, org)
	if err != nil || len(summary.Accruing) != 1 || len(summary.Accruing[0].Items) != 2 || summary.InProgress != initial.Amount+22176 {
		t.Fatal("missing open period", err)
	}
	if err := e.svc.ClosePeriod(ctx, id); !isPostponed(err) {
		t.Fatal("premature close", err)
	}
	_, end := domain.MonthWindow(start)
	e.clk.Set(end)
	for i := 0; i < 2; i++ {
		if err := e.svc.ClosePeriod(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	p := e.payout(id)
	summary, err = e.svc.Summary(ctx, org)
	if err != nil || len(summary.Accruing) != 0 || summary.InProgress != initial.Amount+p.Amount {
		t.Fatal("double-counted period", err)
	}
	manual, err := e.svc.Store.(domain.WorkflowStore).ManualReview(ctx, id)
	if err != nil || manual {
		t.Fatal("automatic mode not inherited", err)
	}
	if p.Amount != 22176 || !p.IsPeriod() || e.jobs(app.SendKey(p.ID)) != 1 {
		t.Fatal("invalid grouped payout")
	}
	store := e.svc.Store.(domain.WorkflowStore)
	w, err := store.Workflow(ctx, p.ID, false)
	if err != nil || w.Terms.Amount != p.Amount || w.Terms.Variables == nil || len(w.Terms.Variables.Table) != 2 {
		t.Fatal("missing act", err)
	}
	for tick := 0; tick < 5; tick++ {
		if tick == 2 {
			provider.task.Status = "accepting"
		}
		if err := e.svc.DrivePayout(ctx, p.ID); err != nil && !isPostponed(err) {
			t.Fatal(err)
		}
	}
	fee := money.Kopecks(10)
	amount := p.Amount
	provider.task.Status = "paid"
	provider.task.Commission = &fee
	provider.task.ExecutorAmount = &amount
	for i := 0; i < 2; i++ {
		if err := e.svc.DrivePayout(ctx, p.ID); err != nil && !isPostponed(err) {
			t.Fatal(err)
		}
	}
	if provider.creates != 1 || provider.actions["pay"] != 1 || provider.actions["sign_act"] != 1 || e.placements.paidCount() != 2 || e.payout(p.ID).Status != domain.StatusSucceeded {
		t.Fatalf("unexpected settlement: creates=%d, actions=%v, paid=%d", provider.creates, provider.actions, e.placements.paidCount())
	}
	if e.count("SELECT count(*) FROM ledger_transaction WHERE payout_id=$1 AND placement_id IS NULL", p.ID) != 1 {
		t.Fatal("expected a single ledger entry")
	}
}
