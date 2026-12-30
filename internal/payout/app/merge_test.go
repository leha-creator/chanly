package app_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	accountdomain "github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/payout/app"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func prepareMergeLine(t *testing.T, e *env, p domain.Payout) {
	t.Helper()
	_, err := e.d.Pool.Exec(context.Background(), `UPDATE placement SET blogger_organization_id=$2,status='accepted',
 payout_amount=$3,performance_share=10000,fee_charged=total_amount-$3,refund_amount=0,status_changed_at=now() WHERE id=$1`, p.PlacementID, p.BloggerOrganizationID, p.Amount)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMergeBankTransferAndSettleOnce(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	org := e.blogger(accountdomain.LegalEntity)
	for _, amount := range []int{1200, 2400} {
		_, id := e.accepted(org, money.Kopecks(amount))
		prepareMergeLine(t, e, e.payout(id))
	}
	if _, err := e.d.Pool.Exec(ctx, "INSERT INTO blogger_profile(organization_id,created_at,updated_at) VALUES($1,now(),now()) ON CONFLICT DO NOTHING", org); err != nil {
		t.Fatal(err)
	}
	scope := domain.ScheduleScope{OrganizationID: org}
	if err := e.svc.ChangeSchedule(ctx, e.admin, scope, domain.ScheduleMonthly, 1, uuid.Nil, "за месяц"); err != nil {
		t.Fatal(err)
	}
	preview, token, err := e.svc.MergePreview(ctx, org)
	if err != nil || preview == nil || len(preview.Items) != 2 {
		t.Fatal(preview, err)
	}
	if err = e.svc.MergePending(ctx, e.admin, org, 2, token, "сверено"); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.MergePending(ctx, e.admin, org, 2, token, "повтор"); err == nil {
		t.Fatal("merged twice")
	}
	var id uuid.UUID
	var end time.Time
	if err = e.d.Pool.QueryRow(ctx, "SELECT id,ends_at FROM payout_period WHERE organization_id=$1", org).Scan(&id, &end); err != nil {
		t.Fatal(err)
	}
	e.clk.Set(end)
	if err = e.svc.ClosePeriod(ctx, id); err != nil {
		t.Fatal(err)
	}
	p := e.payout(id)
	if p.Amount != 3600 || !p.IsPeriod() || p.Method != domain.MethodBankTransfer || e.jobs(app.SendKey(id)) != 0 {
		t.Fatal(p)
	}
	renderer := &actRecorder{}
	e.svc.LegalActs = renderer
	act, err := e.svc.BloggerAct(ctx, org, id)
	if err != nil || len(renderer.doc.Lines) != 2 || renderer.doc.Lines[0].Amount+renderer.doc.Lines[1].Amount != p.Amount {
		t.Fatalf("period act: %v, lines %v", err, renderer.doc.Lines)
	}
	if _, err := e.svc.BloggerAct(ctx, uuid.New(), id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign act: %v", err)
	}
	for range 2 {
		if _, err = e.svc.MarkLegalPaid(ctx, id, e.admin, uuid.Nil, "п/п 101", "перевод"); err != nil {
			t.Fatal(err)
		}
	}
	again, err := e.svc.AdminAct(ctx, id)
	if err != nil || !bytes.Equal(again, act) || renderer.calls != 1 {
		t.Fatalf("stored act: %v, renders %d", err, renderer.calls)
	}
	if e.payable(org) != 0 || e.placements.paidCount() != 2 || e.count("SELECT count(*) FROM ledger_transaction WHERE payout_id=$1", id) != 1 {
		t.Fatal("invalid settlement")
	}
}

type actRecorder struct {
	doc   domain.LegalAct
	calls int
}

func (r *actRecorder) RenderLegalAct(doc domain.LegalAct) ([]byte, error) {
	r.doc = doc
	r.calls++
	return []byte("%PDF-test"), nil
}

func TestMergePreparedManual(t *testing.T) {
	ctx := context.Background()
	e, _, p, _ := setupScheduledBlogger(t)
	prepareMergeLine(t, e, p)
	if err := e.svc.Send(ctx, p.ID, 1); err != nil && !isPostponed(err) {
		t.Fatal(err)
	}
	org := p.BloggerOrganizationID
	preview, token, err := e.svc.MergePreview(ctx, org)
	if err != nil || preview == nil || len(preview.Items) != 1 {
		t.Fatal(preview, err)
	}
	if _, err = e.d.Pool.Exec(ctx, "INSERT INTO payout_schedule_exclusion VALUES($1,true)", p.PlacementID); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.MergePending(ctx, e.admin, org, 2, token, "проверка"); err == nil {
		t.Fatal("stale preview accepted")
	}
	if _, err = e.d.Pool.Exec(ctx, "UPDATE payout_schedule_exclusion SET separate=false WHERE placement_id=$1", p.PlacementID); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.MergePending(ctx, e.admin, org, 2, token, "проверка"); err != nil {
		t.Fatal(err)
	}
	if e.count("SELECT count(*) FROM payout WHERE id=$1", p.ID) != 0 || e.count("SELECT count(*) FROM payout_period_item WHERE placement_id=$1", p.PlacementID) != 1 {
		t.Fatal("expected one accrual")
	}
	if e.count("SELECT count(*) FROM payout_period WHERE organization_id=$1 AND NOT allow_automatic", org) != 1 {
		t.Fatal("lost manual review")
	}
}
