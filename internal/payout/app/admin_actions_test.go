package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func TestAdminManualBatchAtomic(t *testing.T) {
	ctx := context.Background()
	e, api, p := workflowEnv(t)
	_, id := e.accepted(p.BloggerOrganizationID, 20000)
	for _, ids := range [][]uuid.UUID{nil, {p.ID, p.ID}, {p.ID, uuid.MustParse("ffffffff-ffff-ffff-ffff-ffffffffffff")}, make([]uuid.UUID, 51)} {
		if err := e.svc.EnableManualBatch(ctx, ids, e.admin, "pause"); err == nil {
			t.Fatal("invalid batch accepted")
		}
	}
	if e.count("SELECT count(*) FROM audit_log WHERE action='payout.enable_manual' AND object_id=$1", p.ID.String()) != 0 {
		t.Fatal("audit survived rollback")
	}
	if err := e.svc.EnableManualBatch(ctx, []uuid.UUID{id, p.ID}, e.admin, "pause"); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []uuid.UUID{id, p.ID} {
		r, err := e.svc.ReviewPayout(ctx, pid)
		if err != nil || !r.Manual || r.CanEnableManual {
			t.Fatal(err)
		}
		if e.count("SELECT count(*) FROM audit_log WHERE action='payout.enable_manual' AND object_id=$1", pid.String()) != 1 {
			t.Fatal("missing audit")
		}
	}
	if api.creates != 0 || len(api.actions) != 0 {
		t.Fatal("batch wrote to provider")
	}
}

func TestAdminReconcileNeverDispatchesApprovedAction(t *testing.T) {
	ctx := context.Background()
	e, api, id, _ := approvedAct(t)
	review := func() {
		t.Helper()
		if err := e.svc.ReconcileAdminPayout(ctx, id, e.admin); err != nil {
			t.Fatal(err)
		}
		if api.creates != 1 || len(api.actions) != 0 {
			t.Fatal("reconciliation sent an action")
		}
	}
	review()
	api.task.Status = "completed"
	api.task.UpdatedAt = api.task.UpdatedAt.Add(time.Minute)
	review()
	rows, page, err := e.svc.AdminPage(ctx, domain.AdminFilter{Queue: "action", Limit: 50, Search: "77"})
	if err != nil || page.Total != 1 || len(rows) != 1 || rows[0].Registry.Stage != "pay" || rows[0].Registry.Switchable {
		t.Fatalf("expected pay queue: %d %v", page.Total, err)
	}
	api.task.Status = "paid"
	api.task.UpdatedAt = api.task.UpdatedAt.Add(time.Minute)
	api.task.ExecutorAmount = &api.task.Amount
	api.task.ReceiptURL = "https://example.test/receipt"
	review()
	review()
	if e.payout(id).Status != domain.StatusSucceeded || e.payout(id).ReceiptURL == "" || e.count("SELECT count(*) FROM ledger_transaction WHERE payout_id=$1", id) != 1 {
		t.Fatal("settlement not idempotent")
	}
	if e.count("SELECT count(*) FROM audit_log WHERE action='payout.reconcile' AND object_id=$1", id.String()) != 4 {
		t.Fatal("missing audit")
	}
}

func TestAdminRegistryQueuesAcrossPages(t *testing.T) {
	ctx := context.Background()
	e, _, p := rejectedAct(t)
	_, id := e.accepted(p.BloggerOrganizationID, money.Kopecks(20000))
	if _, err := e.d.Pool.Exec(ctx, "UPDATE job SET last_error='rocketwork deposit is insufficient: deposit 0 < 20000' WHERE dedupe_key=$1", "send_payout:"+id.String()); err != nil {
		t.Fatal(err)
	}
	for queue, stage := range map[string]string{"action": "deposit", "error": "create_failed"} {
		rows, page, err := e.svc.AdminPage(ctx, domain.AdminFilter{Limit: 1, Queue: queue})
		if err != nil || len(rows) != 1 || page.Total != 1 || rows[0].Registry.Stage != stage {
			t.Fatalf("%s: %+v %v", queue, page.Entries, err)
		}
		all := page.Queues[len(page.Queues)-1]
		if all.Queue != "all" || all.Count != 2 || all.Amount != int64(p.Amount)+20000 {
			t.Fatal(page.Queues)
		}
	}
}

func TestStoppedPreparation(t *testing.T) {
	ctx := context.Background()
	e, _, p := workflowEnv(t)
	for _, tc := range []struct{ state, stage, note string }{
		{"failed", "preparation_failed", "Не удалось сформировать акт. Проверьте ссылку на публикацию и данные канала. Автоматические попытки остановлены."},
		{"pending", "preparing", "Ожидается подготовка условий сделки."},
	} {
		if _, err := e.d.Pool.Exec(ctx, "UPDATE job SET status=$2,last_error='payout: invalid payout: act row' WHERE dedupe_key=$1", "send_payout:"+p.ID.String(), tc.state); err != nil {
			t.Fatal(err)
		}
		rows, _, err := e.svc.AdminPage(ctx, domain.AdminFilter{Limit: 10})
		if err != nil || len(rows) != 1 || rows[0].Registry.Stage != tc.stage {
			t.Fatalf("%v %v", rows, err)
		}
		r, err := e.svc.ReviewPayout(ctx, p.ID)
		if err != nil || r.Note != tc.note {
			t.Fatalf("%s %v", r.Note, err)
		}
	}
}
