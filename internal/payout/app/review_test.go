package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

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
	for _, action := range []string{"create", "complete", "sign_act", "pay"} {
		r, err := e.svc.ReviewPayout(ctx, id)
		if err != nil || r.NextAction != action || !r.Manual {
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
	if provider.creates != 1 || provider.actions["complete"] != 1 || provider.actions["sign_act"] != 1 || provider.actions["pay"] != 1 {
		t.Fatal(provider.actions)
	}
	if n := e.count("SELECT count(*) FROM payout_step_approval WHERE payout_id=$1", id); n != 4 {
		t.Fatal(n)
	}
}
