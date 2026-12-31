package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func TestWorkflowNewPayoutAfterSwitchToAutomatic(t *testing.T) {
	ctx := context.Background()
	e, provider, old := workflowEnv(t)
	if err := e.svc.ChangeReviewDefault(ctx, e.admin, true, 1, "manual review"); err != nil {
		t.Fatal(err)
	}
	_, pending := e.accepted(old.BloggerOrganizationID, 10000)
	if err := e.svc.ChangeReviewDefault(ctx, e.admin, false, 2, "enable automatic payouts"); err != nil {
		t.Fatal(err)
	}
	_, id := e.accepted(old.BloggerOrganizationID, 10000)
	if err := e.svc.Send(ctx, pending, 1); err != nil || provider.creates != 0 {
		t.Fatalf("existing payout: creates=%d, err=%v", provider.creates, err)
	}
	if err := e.svc.Send(ctx, id, 1); !isPostponed(err) || provider.creates != 1 {
		t.Fatalf("new payout: creates=%d, err=%v", provider.creates, err)
	}
}

func TestWorkflowAutomaticContinuesExistingTask(t *testing.T) {
	ctx := context.Background()
	e, provider, p := workflowEnv(t)
	if err := e.svc.Send(ctx, p.ID, 1); !isPostponed(err) {
		t.Fatal(err)
	}
	if err := e.svc.EnableManualPayout(ctx, p.ID, e.admin, "check act"); err != nil {
		t.Fatal(err)
	}
	off := false
	fee := money.Kopecks(10)
	provider.task.Autosignable, provider.task.Autopayable, provider.task.Commission = &off, &off, &fee
	provider.task.Status = "accepting"
	r, err := e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || !r.CanEnableAutomatic || r.NextAction != "sign_act" {
		t.Fatalf("unexpected step %s (%s): %v", r.NextAction, r.Note, err)
	}
	if err = e.svc.EnableAutomaticPayout(ctx, p.ID, e.admin, r.NextAction, r.Token, "act verified"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err = e.svc.PollPayout(ctx, p.ID); err != nil && !isPostponed(err) {
			t.Fatal(err)
		}
	}
	if provider.creates != 1 || provider.actions["sign_act"] != 1 || provider.actions["pay"] != 1 {
		t.Fatalf("creates=%d, actions=%v", provider.creates, provider.actions)
	}
}

func TestWorkflowManualReview(t *testing.T) {
	ctx := context.Background()
	e, provider, old := workflowEnv(t)
	if err := e.svc.ChangeReviewDefault(ctx, e.admin, true, 1, "review new tasks"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ChangeReviewDefault(ctx, e.admin, false, 1, "stale"); !errors.Is(err, domain.ErrInvalidPayoutState) {
		t.Fatal(err)
	}
	_, id := e.accepted(old.BloggerOrganizationID, 10000)
	if err := e.svc.ChangeReviewDefault(ctx, e.admin, false, 2, "new only"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Send(ctx, id, 1); err != nil || provider.creates != 0 {
		t.Fatal("unapproved create", err)
	}
	for _, action := range []string{"create", "sign_act", "pay"} {
		if action == "sign_act" {
			provider.task.Documents.AcceptanceSigningURL = "https://example.test/act"
			waiting, err := e.svc.ReviewPayout(ctx, id)
			if err != nil || waiting.NextAction != "" || waiting.Token != "" || waiting.ExecutorActURL != provider.task.Documents.AcceptanceSigningURL || len(provider.actions) != 0 {
				t.Fatal("expected executor signature", err)
			}
			provider.task.Documents.AcceptanceSigningURL = ""
			waiting, err = e.svc.ReviewPayout(ctx, id)
			if err != nil || waiting.ExecutorActURL != "" || waiting.NextAction != "" {
				t.Fatal("stale link or unexpected action")
			}
			provider.task.Status = "accepting"
		}
		r, err := e.svc.ReviewPayout(ctx, id)
		if err != nil || r.NextAction != action || !r.Manual || r.ExecutorActURL != "" {
			t.Fatalf("expected %s got %s (%s) %v", action, r.NextAction, r.Note, err)
		}
		if err = e.svc.ApproveStep(ctx, id, e.admin, action, "stale", "approved"); !errors.Is(err, domain.ErrInvalidPayoutState) {
			t.Fatal(err)
		}
		if action != "pay" {
			if err = e.svc.ApproveStep(ctx, id, e.admin, "pay", r.Token, "skip"); !errors.Is(err, domain.ErrInvalidPayoutState) {
				t.Fatal(err)
			}
		}
		if err = e.svc.ApproveStep(ctx, id, e.admin, action, r.Token, "approved"); err != nil {
			t.Fatal(err)
		}
		if err = e.svc.ApproveStep(ctx, id, e.admin, action, r.Token, "duplicate"); !errors.Is(err, domain.ErrInvalidPayoutState) {
			t.Fatal(err)
		}
		if action == "pay" {
			changed := money.Kopecks(11)
			original := provider.task.Commission
			provider.task.Commission = &changed
			if err = e.svc.DrivePayout(ctx, id); !errors.Is(err, domain.ErrInvalidPayoutState) || provider.actions["pay"] != 0 {
				t.Fatal("changed commission", err)
			}
			provider.task.Commission = original
		}
		if err = e.svc.DrivePayout(ctx, id); !isPostponed(err) {
			t.Fatal(err)
		}
		off := false
		fee := money.Kopecks(10)
		provider.task.Autosignable, provider.task.Autopayable, provider.task.Commission = &off, &off, &fee
		if err = e.svc.ApplyPayout(ctx, "77"); err != nil && !isPostponed(err) {
			t.Fatal(err)
		}
		if action != "pay" && provider.actions["pay"] != 0 {
			t.Fatal("early payment")
		}
	}
	if provider.creates != 1 || provider.actions["complete"] != 0 || provider.actions["sign_act"] != 1 || provider.actions["pay"] != 1 {
		t.Fatal(provider.actions)
	}
	if n := e.count("SELECT count(*) FROM payout_step_approval WHERE payout_id=$1", id); n != 3 {
		t.Fatal(n)
	}
}

func TestWorkflowSwitchExistingToManual(t *testing.T) {
	ctx := context.Background()
	e, provider, p := workflowEnv(t)
	_, err := e.d.Pool.Exec(ctx, "UPDATE job SET last_error='rocketwork deposit is insufficient: deposit 250000 < 300000' WHERE dedupe_key=$1", "send_payout:"+p.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || !r.CanEnableManual || r.CanRetryCreate || r.DepositAvailable == nil || *r.DepositAvailable != 250000 || *r.DepositRequired != 300000 {
		t.Fatal("missing deposit wait", err)
	}
	if err = e.svc.EnableManualPayout(ctx, p.ID, e.admin, "pause"); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.EnableManualPayout(ctx, p.ID, e.admin, "duplicate"); !errors.Is(err, domain.ErrInvalidPayoutState) {
		t.Fatal(err)
	}
	if err = e.svc.Send(ctx, p.ID, 1); err != nil || provider.creates != 0 {
		t.Fatal("automatic send after switch", err)
	}
	r, err = e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || !r.Manual || r.CanEnableManual || r.CanRetryCreate || r.NextAction != "create" {
		t.Fatal("manual review unavailable", err)
	}
	if n := e.count("SELECT count(*) FROM audit_log WHERE action='payout.enable_manual' AND object_id=$1", p.ID.String()); n != 1 {
		t.Fatal(n)
	}
	manual, _, err := e.svc.ReviewDefault(ctx)
	if err != nil || manual {
		t.Fatal("changed default", err)
	}
}

func TestWorkflowRejectedCreateReviewActions(t *testing.T) {
	ctx := context.Background()
	e, provider, p := rejectedAct(t)
	r, err := e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || !r.CanEnableManual || !r.CanRetryCreate || r.Steps[0].Diagnostic != "HTTP 400 TABLE.COST" {
		t.Fatal("missing rejection", err)
	}
	if err = e.svc.EnableManualPayout(ctx, p.ID, e.admin, "pause"); err != nil {
		t.Fatal(err)
	}
	r, err = e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || r.CanEnableManual || !r.CanRetryCreate || r.NextAction != "" {
		t.Fatal("rejection reset by mode change", err)
	}
	provider.visible = false
	provider.lowDeposit = true
	if _, err = e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "deposit check", p.Amount, 100); !errors.Is(err, domain.ErrRetryDeposit) || e.payout(p.ID).Status != domain.StatusCreated {
		t.Fatal("retired without funds", err)
	}
	provider.lowDeposit = false
	next, err := e.svc.RetryRejectedCreate(ctx, p.ID, e.admin, "reviewed", p.Amount, 100)
	if err != nil {
		t.Fatal(err)
	}
	r, err = e.svc.ReviewPayout(ctx, next.ID)
	if err != nil || !r.Manual || r.CanRetryCreate || r.CanEnableManual || r.NextAction != "" {
		t.Fatal("retry not held", err)
	}
	r, err = e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || r.CanEnableManual || r.CanRetryCreate || r.Steps[0].Diagnostic != "HTTP 400 TABLE.COST" {
		t.Fatal("old evidence changed", err)
	}
}

func TestWorkflowNoRetryOnUncertainCreate(t *testing.T) {
	ctx := context.Background()
	e, provider, p := workflowEnv(t)
	provider.loseCreate = true
	if err := e.svc.Send(ctx, p.ID, 1); !isPostponed(err) {
		t.Fatal(err)
	}
	r, err := e.svc.ReviewPayout(ctx, p.ID)
	if err != nil || r.CanRetryCreate || r.CanEnableManual || r.Steps[0].Diagnostic == "" {
		t.Fatal("uncertain write", err)
	}
	if err = e.svc.EnableManualPayout(ctx, p.ID, e.admin, "race"); !errors.Is(err, domain.ErrInvalidPayoutState) {
		t.Fatal(err)
	}
}
