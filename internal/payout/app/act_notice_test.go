package app_test

import (
	"context"
	"testing"

	"github.com/leha-creator/chanly/internal/payout/domain"
)

func TestPendingActBackfill(t *testing.T) {
	e, provider, p := workflowEnv(t)
	ctx := context.Background()
	if err := e.svc.DrivePayout(ctx, p.ID); err != nil && !isPostponed(err) {
		t.Fatal(err)
	}
	if err := e.svc.NotifyPendingActs(ctx); err != nil {
		t.Fatal(err)
	}
	if e.notices.count(domain.NoticeActRequired) != 0 {
		t.Fatal("notice without a link")
	}
	agreementSigned := true
	provider.task.ExecutorSigned = &agreementSigned
	provider.task.Documents.AcceptanceSigningURL = "https://example.org/sign"
	if err := e.svc.DrivePayout(ctx, p.ID); err != nil && !isPostponed(err) {
		t.Fatal(err)
	}
	provider.task.Status = "accepting"
	if err := e.svc.NotifyPendingActs(ctx); err != nil {
		t.Fatal(err)
	}
	if e.notices.count(domain.NoticeActRequired) != 0 {
		t.Fatal("notice after executor signed")
	}
	provider.task.Status = "inwork"
	for i := 0; i < 2; i++ {
		if err := e.svc.NotifyPendingActs(ctx); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.DrivePayout(ctx, p.ID); err != nil && !isPostponed(err) {
			t.Fatal(err)
		}
	}
	if got := e.notices.count(domain.NoticeActRequired); got != 1 {
		t.Fatalf("notices: %d", got)
	}
	if pending, err := e.svc.ActPending(ctx, p.ID, p.BloggerOrganizationID); err != nil || !pending {
		t.Fatalf("pending: %v %v", pending, err)
	}
	provider.task.Status = "accepting"
	if err := e.svc.DrivePayout(ctx, p.ID); err != nil && !isPostponed(err) {
		t.Fatal(err)
	}
	if pending, err := e.svc.ActPending(ctx, p.ID, p.BloggerOrganizationID); err != nil || pending {
		t.Fatalf("stale notice: %v %v", pending, err)
	}
}
