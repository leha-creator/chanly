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
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/dbtest"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func setupScheduledBlogger(t *testing.T) (*env, *taskProvider, domain.Payout, func(money.Kopecks) (uuid.UUID, uuid.UUID)) {
	t.Helper()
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
		data := domain.ActData{OrganizationID: po.BloggerOrganizationID, LegalType: domain.SelfEmployed, TaxRegime: "npd", OfferAcceptedAt: start.Add(-72 * time.Hour), OrderNumber: 77, PublicationURL: "https://max.ru/published/77", TopHours: 1, DurationHours: 24, PublishedAt: po.CreatedAt.Add(-25 * time.Hour), RemovedAt: po.CreatedAt.Add(-time.Hour)}
		return data, nil
	})
	if _, err := e.d.Pool.Exec(ctx, "INSERT INTO blogger_profile(organization_id,created_at,updated_at) VALUES($1,now(),now()) ON CONFLICT DO NOTHING", org); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ChangeSchedule(ctx, e.admin, domain.ScheduleScope{OrganizationID: org}, domain.ScheduleMonthly, 1, uuid.Nil, "проверка выплат за период"); err != nil {
		t.Fatal(err)
	}
	accept := func(amount money.Kopecks) (periodID, lineID uuid.UUID) {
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
		return periodID, p.ID
	}

	return e, provider, initial, accept
}
func TestPeriodWorkflowSingleDealAndAtomicSettlement(t *testing.T) {
	ctx := context.Background()
	e, provider, initial, acceptLine := setupScheduledBlogger(t)
	org := initial.BloggerOrganizationID
	accept := func(amount money.Kopecks) uuid.UUID { id, _ := acceptLine(amount); return id }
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

func TestScheduleDetachAnchorAndLastItem(t *testing.T) {
	ctx := context.Background()
	e, _, initial, accept := setupScheduledBlogger(t)
	org := initial.BloggerOrganizationID
	e.clk.Set(time.Now())
	blog := domain.ScheduleScope{OrganizationID: org}
	registry := domain.ScheduleScope{}
	change := func(scope domain.ScheduleScope, mode string, rev int64, period uuid.UUID) error {
		return e.svc.ChangeSchedule(ctx, e.admin, scope, mode, rev, period, "перепроверка графика")
	}
	if err := change(registry, domain.ScheduleMonthly, 1, uuid.Nil); err == nil {
		t.Fatal("stale revision accepted")
	}
	if err := change(blog, domain.ScheduleIndividual, 2, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if err := change(registry, domain.ScheduleMonthly, 3, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	a, err := e.svc.PayoutSchedule(ctx, blog)
	if err != nil || a.Monthly || !a.InheritedMonthly || a.Revision != 4 {
		t.Fatalf("blogger exception lost: %+v %v", a, err)
	}
	if err := change(blog, domain.ScheduleInherit, 4, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	batch, first := accept(12300)
	next, second := accept(9876)
	if next != batch {
		t.Fatal("missing second line")
	}

	if err := change(registry, domain.ScheduleIndividual, 5, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	// Global changes leave existing items alone. Explicit separation only.
	for index, id := range []uuid.UUID{first, second} {
		line := domain.ScheduleScope{PlacementID: id}
		a, err = e.svc.PayoutSchedule(ctx, line)
		if err != nil || a.PeriodID != batch || a.Locked || !a.Monthly {
			t.Fatalf("unexpected open line: %+v %v", a, err)
		}
		rev := int64(6 + index)
		if err := change(line, domain.ScheduleIndividual, rev, uuid.Nil); err == nil {
			t.Fatal("unconfirmed split")
		}
		if err := change(line, domain.ScheduleIndividual, rev, batch); err != nil {
			t.Fatal(err)
		}
		if err := change(line, domain.ScheduleIndividual, rev+1, batch); err == nil {
			t.Fatal("duplicate split")
		}
		if e.count("SELECT count(*) FROM payout WHERE placement_id=$1", id) != 1 {
			t.Fatal("duplicate payout")
		}
		paid, err := e.svc.Store.LatestPayout(ctx, id, false)
		if err != nil || paid.IsPeriod() || paid.Amount != a.Amount || e.jobs(app.SendKey(paid.ID)) != 1 {
			t.Fatal("missing individual payout", err)
		}
		manual, err := e.svc.Store.(domain.WorkflowStore).ManualReview(ctx, paid.ID)
		if err != nil || !manual {
			t.Fatal("detached payout was not held", err)
		}
		if index == 0 && e.count("SELECT count(*) FROM payout_period WHERE anchor_id=$1", second) != 1 {
			t.Fatal("stale anchor")
		}
	}
	if e.count("SELECT count(*) FROM payout_period WHERE id=$1", batch) != 0 {
		t.Fatal("empty header left")
	}
	if err := e.svc.ClosePeriod(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if e.count("SELECT count(*) FROM payout WHERE id=$1", batch) != 0 {
		t.Fatal("paid empty period")
	}
	if err := change(registry, domain.ScheduleMonthly, 8, uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if reopened, _ := accept(2550); reopened == batch {
		t.Fatal("reused cancelled period")
	}
}

func TestPeriodEarlySwitchToAutomatic(t *testing.T) {
	ctx := context.Background()
	e, provider, initial, accept := setupScheduledBlogger(t)
	e.clk.Set(time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC))
	id, _ := accept(10000)
	e.clk.Set(e.clk.Now().Add(time.Minute))
	list, err := e.svc.OpenPeriods(ctx, id)
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	if err = e.svc.CloseEarly(ctx, app.EarlyDecision{ID: id, Amount: list[0].Amount, Token: list[0].Token, Admin: e.admin, Reason: "early close"}); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.ReviewPayout(ctx, id)
	if err != nil || !r.CanEnableAutomatic || r.NextAction != "create" {
		t.Fatalf("automatic unavailable: %v %s %s %v", err, r.NextAction, r.Note, r.Payout.ReconciliationRequired)
	}
	enable := func(token string) error {
		return e.svc.EnableAutomaticPayout(ctx, id, e.admin, r.NextAction, token, "checked period")
	}
	if err = enable("stale"); err != domain.ErrInvalidPayoutState {
		t.Fatal(err)
	}
	if err = enable(r.Token); err != nil {
		t.Fatal(err)
	}
	if err = enable(r.Token); err != domain.ErrInvalidPayoutState {
		t.Fatal(err)
	}
	if err = e.svc.EnableManualPayout(ctx, id, e.admin, "pause"); err != nil {
		t.Fatal(err)
	}
	if err = enable(r.Token); err != domain.ErrInvalidPayoutState {
		t.Fatal("replayed decision", err)
	}
	r, err = e.svc.ReviewPayout(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err = enable(r.Token); err != nil {
		t.Fatal(err)
	}
	if manual, err := e.svc.Store.(domain.WorkflowStore).ManualReview(ctx, initial.ID); err != nil || !manual {
		t.Fatal("other payout changed", err)
	}
	if provider.creates != 0 {
		t.Fatal("sent inside transaction")
	}
	if err = e.svc.PollPayout(ctx, id); !isPostponed(err) || provider.creates != 1 {
		t.Fatal("create", err, provider.creates)
	}
}

func TestPeriodEarlyCutAndReplay(t *testing.T) {
	ctx := context.Background()
	e, provider, initial, accept := setupScheduledBlogger(t)
	e.clk.Set(time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC))
	var id uuid.UUID
	for _, n := range []money.Kopecks{300000, 300000, 300000, 300000, 300000, 300000, 300000, 300000, 650000} {
		id, _ = accept(n)
	}
	e.clk.Set(e.clk.Now().Add(time.Minute))
	list, err := e.svc.OpenPeriods(ctx, id)
	if err != nil || len(list) != 1 || list[0].Amount != 3050000 || list[0].Blocked != "" {
		t.Fatalf("preview %+v %v", list, err)
	}
	d := app.EarlyDecision{ID: id, Amount: list[0].Amount, Token: list[0].Token, Admin: e.admin, Reason: "Досрочное согласование"}
	bad := d
	bad.Amount++
	if err := e.svc.CloseEarly(ctx, bad); err == nil {
		t.Fatal("stale amount")
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- e.svc.CloseEarly(ctx, d) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.CloseEarly(ctx, bad); err == nil {
		t.Fatal("mismatched replay")
	}
	if err := e.svc.CloseEarly(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ClosePeriod(ctx, id); err != nil {
		t.Fatal(err)
	}
	manual, err := e.svc.Store.(domain.WorkflowStore).ManualReview(ctx, id)
	if err != nil || !manual || provider.creates != 0 || e.payout(id).Amount != 3050000 {
		t.Fatal("must require review", err)
	}
	summary, err := e.svc.Summary(ctx, initial.BloggerOrganizationID)
	if err != nil || len(summary.Accruing) != 0 {
		t.Fatal("empty remainder", err)
	}
	e.clk.Set(e.clk.Now().Add(time.Hour))
	next, _ := accept(400000)
	e.clk.Set(time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC))
	last, _ := accept(350000)
	if next == id || last != next {
		t.Fatal("incorrect remainder")
	}
	e.clk.Set(time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC))
	if err := e.svc.ClosePeriod(ctx, next); err != nil {
		t.Fatal(err)
	}
	if e.payout(next).Amount != 750000 {
		t.Fatal("invalid automatic amount")
	}
}

func TestPeriodCutFutureFactsAndChangedComposition(t *testing.T) {
	ctx := context.Background()
	e, _, _, accept := setupScheduledBlogger(t)
	e.clk.Set(time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC))
	source := e.svc.ActSource
	available := e.clk.Now().Add(2 * time.Hour)
	e.svc.ActSource = payoutActSource(func(ctx context.Context, p domain.Payout) (domain.ActData, error) {
		row, err := source.ForAct(ctx, p)
		row.RemovedAt = available
		return row, err
	})
	id, _ := accept(40000)
	_, _ = accept(50000)
	e.clk.Set(e.clk.Now().Add(time.Minute))
	verify := func() app.PeriodPreview {
		rows, err := e.svc.OpenPeriods(ctx, id)
		if err != nil || len(rows) != 1 {
			t.Fatal(err)
		}
		return rows[0]
	}
	preview := verify()
	if preview.Amount != 90000 || preview.Blocked == "" || !preview.ReadyAt.Equal(available) {
		t.Fatal(preview)
	}
	d := app.EarlyDecision{ID: id, Amount: preview.Amount, Token: preview.Token, Admin: e.admin, Reason: "Проверка дат"}
	if err := e.svc.CloseEarly(ctx, d); err == nil {
		t.Fatal("future document")
	}
	e.clk.Set(available)
	if ready := verify(); ready.Blocked != "" {
		t.Fatal(ready.Blocked)
	}
	_, _ = accept(200)
	e.clk.Set(available.Add(time.Minute))
	if err := e.svc.CloseEarly(ctx, d); err == nil || e.count("SELECT count(*) FROM payout WHERE id=$1", id) != 0 {
		t.Fatal("stale confirmation")
	}
}

func TestPeriodRuleTransitionAndRepeatedCut(t *testing.T) {
	ctx := context.Background()
	e, _, initial, accept := setupScheduledBlogger(t)
	org := initial.BloggerOrganizationID
	e.clk.Set(time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC))
	id, _ := accept(1200)
	scope := domain.ScheduleScope{OrganizationID: org}
	if err := e.svc.SetSchedule(ctx, e.admin, scope, domain.ScheduleMonthly, 2, uuid.Nil, "Каждый понедельник", "weekly:1"); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		e.clk.Set(e.clk.Now().Add(time.Minute))
		rows, err := e.svc.OpenPeriods(ctx, id)
		if err != nil || len(rows) != 1 || !rows[0].End.Equal(time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC)) {
			t.Fatal(rows, err)
		}
		if err = e.svc.CloseEarly(ctx, app.EarlyDecision{ID: id, Amount: rows[0].Amount, Token: rows[0].Token, Admin: e.admin, Reason: "Ручная проверка"}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			id, _ = accept(800)
		}
	}
	e.clk.Set(time.Date(2026, 12, 31, 21, 0, 0, 0, time.UTC))
	id, _ = accept(900)
	rows, err := e.svc.OpenPeriods(ctx, id)
	if err != nil || len(rows) != 1 || !rows[0].Start.Equal(e.clk.Now()) || !rows[0].End.Equal(e.clk.Now().Add(72*time.Hour)) {
		t.Fatal(rows, err)
	}
}

func TestPeriodMigrationPopulated(t *testing.T) {
	ctx := context.Background()
	e, _, initial, accept := setupScheduledBlogger(t)
	id, _ := accept(4500)
	org := initial.BloggerOrganizationID
	for _, direction := range []string{db.MigrateDown, db.MigrateDown, db.MigrateUp, db.MigrateUp} {
		if err := db.MigrateURL(ctx, e.d.OwnerURL, dbtest.AppRole, direction, logx.Discard()); err != nil {
			t.Fatal(err)
		}
	}
	prior, err := e.svc.OpenPeriods(ctx, id)
	if err != nil || len(prior) != 1 || !prior[0].PlannedEnd.Equal(prior[0].End) || prior[0].Amount != 4500 || e.jobs(app.KindClosePeriod+":"+id.String()) != 1 {
		t.Fatal(prior, err)
	}
	state, err := e.svc.PayoutSchedule(ctx, domain.ScheduleScope{OrganizationID: org})
	if err != nil || !state.Monthly || state.Calendar != "monthly" {
		t.Fatal(state, err)
	}
	// The previous binary may create a header during a rolling release.
	line := ledgertest.NewPlacement(t, e.d.Pool, e.advertiser, 1500)
	var sameEnd bool
	if err := e.d.Pool.QueryRow(ctx, `INSERT INTO payout_period(id,organization_id,anchor_id,starts_at,ends_at,allow_automatic)
 SELECT $1,organization_id,$2,ends_at,ends_at + interval '1 month',false FROM payout_period WHERE id=$3 RETURNING planned_end = ends_at`, uuid.New(), line.ID, id).Scan(&sameEnd); err != nil || !sameEnd {
		t.Fatal("old insert must preserve the planned cutoff", err)
	}
	if got, _ := accept(5500); got != id {
		t.Fatal("scheduled work lost on upgrade")
	}
	e.clk.Set(prior[0].End)
	if err = e.svc.ClosePeriod(ctx, id); err != nil || e.payout(id).Amount != 10000 {
		t.Fatal(err)
	}
}
