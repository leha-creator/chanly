package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/leha-creator/chanly/internal/payout/domain"
)

func rejectedAct(t *testing.T) (*env, *taskProvider, domain.Payout) {
	ctx := context.Background()
	e, provider, p := workflowEnv(t)
	provider.rejectCreate = true
	e.svc.Config.AgreementTemplate.MaxCommission = 0
	e.svc.Config.AgreementTemplate.CommissionUnlimited = true
	e.svc.Config.ActTemplates = &domain.ActTemplates{SelfEmployed: "Акт СМЗ", Entrepreneur: "Акт ИП", EntrepreneurNPD: "Акт ИП на НПД"}
	e.svc.ActSource = payoutActSource(func(ctx context.Context, po domain.Payout) (domain.ActData, error) {
		return domain.ActData{OrganizationID: po.BloggerOrganizationID, LegalType: domain.SelfEmployed, TaxRegime: "npd",
			OfferAcceptedAt: po.CreatedAt.Add(-72 * time.Hour), OrderNumber: 77, PublicationURL: "https://max.ru/published/77",
			TopHours: 1, DurationHours: 24, PublishedAt: po.CreatedAt.Add(-25 * time.Hour), RemovedAt: po.CreatedAt.Add(-time.Hour)}, nil
	})
	if err := e.svc.Send(ctx, p.ID, 1); !isPostponed(err) {
		t.Fatal(err)
	}
	return e, provider, p
}

func TestWorkflowLinkCreatedTask(t *testing.T) {
	ctx := context.Background()
	e, provider, p := rejectedAct(t)
	link := func(id domain.Payout) error { return e.svc.LinkCreatedTask(ctx, id.ID, 77, e.admin, "verified task") }
	if err := link(p); !errors.Is(err, domain.ErrPayoutNotRetryable) {
		t.Fatal(err)
	}
	next, err := e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "review", p.Amount, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.svc.Send(ctx, next.ID, 1); !isPostponed(err) {
		t.Fatal(err)
	}
	store := e.svc.Store.(domain.WorkflowStore)
	w, err := store.Workflow(ctx, next.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.ExecutorBinding(ctx, w.Scope, next.BloggerOrganizationID)
	if err != nil {
		t.Fatal(err)
	}
	a := w.Terms
	off, on := false, true
	fee := a.MaxCommission
	task := domain.ProviderTask{ID: 77, ExternalID: w.ExternalID, Type: "OneTime", Status: "inwork", Amount: a.Amount,
		ExecutorID: b.ExecutorID, ExecutorINN: b.LookupValue, EmploymentKind: a.EmploymentKind, ActRequired: &a.ActRequired, TaxRetention: &a.TaxRetention,
		SignatureForm: "manual", DocumentNumber: a.DocumentNumber, DocumentDate: a.DocumentDate, PeriodFrom: a.PeriodFrom, PeriodTo: a.PeriodTo,
		Autosignable: &off, Autopayable: &off, Commission: &fee}
	for _, change := range []func(*domain.ProviderTask){
		func(v *domain.ProviderTask) { v.DocumentNumber = "" }, func(v *domain.ProviderTask) { v.DocumentDate = "2001-01-01" },
		func(v *domain.ProviderTask) { v.PeriodTo = "" }, func(v *domain.ProviderTask) { v.ExternalID = p.ID.String() },
		func(v *domain.ProviderTask) { v.ID++ }, func(v *domain.ProviderTask) { v.Amount++ }, func(v *domain.ProviderTask) { v.ExecutorINN = "wrong" },
		func(v *domain.ProviderTask) { v.Autosignable = &on }, func(v *domain.ProviderTask) { v.Autopayable = nil },
		func(v *domain.ProviderTask) { v.HasSettlementActivity = true }, func(v *domain.ProviderTask) { f := fee + 1; v.Commission = &f },
	} {
		provider.task = task
		change(&provider.task)
		if err = link(next); !errors.Is(err, domain.ErrInvalidPayout) {
			t.Fatalf("incorrect task accepted: %v", err)
		}
	}
	provider.task = task
	e.clk.Advance(2 * time.Hour)
	if err = link(next); err != nil {
		t.Fatal(err)
	}
	if err = link(next); !errors.Is(err, domain.ErrPayoutNotRetryable) {
		t.Fatal(err)
	}
	if got := e.payout(next.ID); got.Status != domain.StatusSent || got.ExternalID != "77" || !got.ReconciliationRequired {
		t.Fatal("missing hold")
	}
	w, err = store.Workflow(ctx, next.ID, false)
	if err != nil || w.TaskID == nil || *w.TaskID != 77 || w.Phase != "reconcile" || w.ObservedStatus != "inwork" || w.Terms.SignatureForm != "online" {
		t.Fatal("invalid workflow", err)
	}
	op, err := store.Operation(ctx, next.ID, "create")
	if err != nil || op.State != domain.OperationRejected {
		t.Fatal("lost rejection", err)
	}
	provider.task.Status = "completed"
	if err = e.svc.ApplyPayout(ctx, "77"); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.PollPayout(ctx, next.ID); err != nil {
		t.Fatal(err)
	}
	if provider.creates != 2 || len(provider.actions) != 0 {
		t.Fatal("unexpected provider write")
	}
	// A linked production task can already have an approved but rejected complete.
	if _, err = e.d.Pool.Exec(ctx, "INSERT INTO payout_step_approval(payout_id,action,task_id,provider_status,commission,admin_id,approved_at) VALUES ($1,'complete',77,'inwork',$2,$3,now())", next.ID, fee, e.admin); err != nil {
		t.Fatal(err)
	}
	if _, err = e.d.Pool.Exec(ctx, "INSERT INTO rocketwork_operation(payout_id,action,state,payload_hash,correlation_id,evidence,updated_at,diagnostic) VALUES ($1,'complete','rejected',repeat('a',64),gen_random_uuid(),'provider_rejection',now(),'HTTP 400 inwork')", next.ID); err != nil {
		t.Fatal(err)
	}
	provider.task = task
	provider.task.Documents.AcceptanceSigningURL = "https://example.test/act"
	if err = e.svc.PollPayout(ctx, next.ID); !isPostponed(err) || len(provider.actions) != 0 {
		t.Fatal("retried complete", err)
	}
	review, err := e.svc.ReviewPayout(ctx, next.ID)
	if err != nil || review.NextAction != "" || !review.Manual || review.ExecutorActURL == "" {
		t.Fatal("linked task must wait for executor", err)
	}
	provider.task.Status = "accepting"
	if err = e.svc.ApplyPayout(ctx, "77"); err != nil || len(provider.actions) != 0 {
		t.Fatal("old approval authorized a new step", err)
	}
	review, err = e.svc.ReviewPayout(ctx, next.ID)
	if err != nil || !review.Manual || review.NextAction != "sign_act" || review.ExecutorActURL != "" {
		t.Fatal("linked task was not available for review", err, review.NextAction)
	}
	if err = e.svc.ApproveStep(ctx, next.ID, e.admin, "sign_act", review.Token, "accept work"); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.PollPayout(ctx, next.ID); !isPostponed(err) {
		t.Fatal(err)
	}
	if err = e.svc.ApplyPayout(ctx, "77"); err != nil {
		t.Fatal(err)
	}
	if provider.actions["sign_act"] != 1 || len(provider.actions) != 1 {
		t.Fatal("linked task advanced without approval")
	}
}

func TestWorkflowRejectedCreateOnly(t *testing.T) {
	ctx := context.Background()
	e, provider, p := rejectedAct(t)
	retry := func() (domain.Payout, error) {
		return e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "inspect rejection", p.Amount, 100)
	}
	provider.task.ExternalID = p.ID.String()
	if _, err := retry(); !errors.Is(err, domain.ErrPayoutNotRetryable) {
		t.Fatalf("provider task already exists: %v", err)
	}
	provider.visible, provider.rejectCreate = false, false
	if _, err := e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "wrong amount", p.Amount+1, 100); !errors.Is(err, domain.ErrPayoutNotRetryable) {
		t.Fatal(err)
	}
	type result struct {
		p   domain.Payout
		err error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			next, err := retry()
			results <- result{next, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || !errors.Is(b.err, domain.ErrPayoutNotRetryable) {
		t.Fatalf("expected exactly one attempt: %v / %v", a.err, b.err)
	}
	next := a.p
	if old := e.payout(p.ID); old.Status != domain.StatusFailed || next.Attempt != 2 || next.PlacementID != p.PlacementID || next.Amount != p.Amount || next.ID == p.ID {
		t.Fatal("invalid replacement")
	}
	if err := e.svc.Send(ctx, p.ID, 2); err != nil {
		t.Fatal(err)
	}
	scope := e.svc.Config.ProviderScope
	e.svc.Config.ProviderScope = nil
	if err := e.svc.Send(ctx, next.ID, 1); err != nil {
		t.Fatal(err)
	}
	e.svc.Config.ProviderScope = scope
	if err := e.svc.Send(ctx, next.ID, 1); err != nil {
		t.Fatal(err)
	}
	store := e.svc.Store.(domain.WorkflowStore)
	w, err := store.Workflow(ctx, next.ID, false)
	if err != nil || w.TaskID == nil || w.Terms.MaxCommission != 100 || w.Terms.CommissionUnlimited || w.Terms.CreateOnlyUntil == 0 {
		t.Fatalf("missing create-only snapshot: %v", err)
	}
	if w.Terms.DocumentNumber != "CH-"+next.ID.String() || w.Terms.DocumentName != "Акт СМЗ" || w.Terms.Variables == nil || w.Terms.Variables.Table[0].OrderNumber != "77" {
		t.Fatal("incorrect act snapshot")
	}
	e.clk.Advance(2 * time.Hour)
	for _, status := range []string{"inwork", "accepting", "completed"} {
		provider.task.Status = status
		if err = e.svc.PollPayout(ctx, next.ID); err != nil {
			t.Fatal(err)
		}
		if err = e.svc.ApplyPayout(ctx, "77"); err != nil {
			t.Fatal(err)
		}
	}
	if provider.creates != 2 || len(provider.actions) != 0 || e.payout(next.ID).Status != domain.StatusSent {
		t.Fatal("continued beyond creation")
	}
}

func TestWorkflowCreateOnlyDeadline(t *testing.T) {
	ctx := context.Background()
	e, provider, p := workflowEnv(t)
	provider.rejectCreate = true
	if err := e.svc.Send(ctx, p.ID, 1); !isPostponed(err) {
		t.Fatal(err)
	}
	next, err := e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "expired", p.Amount, 200)
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	if err = e.svc.Send(ctx, next.ID, 1); err != nil || provider.creates != 1 {
		t.Fatalf("expired request dispatched: %v", err)
	}
}

func TestWorkflowRetryRejectedCreateOnlyAgain(t *testing.T) {
	ctx := context.Background()
	e, provider, p := workflowEnv(t)
	provider.rejectCreate = true
	for i := 1; i <= 2; i++ {
		if err := e.svc.Send(ctx, p.ID, 1); !isPostponed(err) {
			t.Fatal(err)
		}
		if err := e.svc.PollPayout(ctx, p.ID); i == 2 && err != nil {
			t.Fatal(err)
		}
		if provider.creates != i {
			t.Fatal("automatic replay after rejection")
		}
		next, err := e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "explicit review", p.Amount, 200)
		if err != nil || next.Attempt != i+1 {
			t.Fatalf("retry %d: %v", i, err)
		}
		if _, err = e.svc.RetryRejectedCreate(ctx, next.ID, e.admin, "not rejected", p.Amount, 200); err == nil {
			t.Fatal("replacement before rejection")
		}
		p = next
	}
	provider.rejectCreate = false
	if err := e.svc.Send(ctx, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	provider.task.Status = "completed"
	if err := e.svc.ApplyPayout(ctx, "77"); err != nil {
		t.Fatal(err)
	}
	w, err := e.svc.Store.(domain.WorkflowStore).Workflow(ctx, p.ID, false)
	if err != nil || w.Terms.MaxCommission != 100 || w.Terms.CreateOnlyUntil == 0 || provider.creates != 3 || len(provider.actions) != 0 {
		t.Fatalf("unexpected follow-up or changed limits: %v", err)
	}
}
