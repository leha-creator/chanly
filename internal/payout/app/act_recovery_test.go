package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func approvedAct(t *testing.T) (*env, *taskProvider, uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	e, p, old := workflowEnv(t)
	if err := e.svc.ChangeReviewDefault(ctx, e.admin, true, 1, "review new tasks"); err != nil {
		t.Fatal(err)
	}
	_, id := e.accepted(old.BloggerOrganizationID, 10000)
	if err := e.svc.Send(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	approve := func(action string) string {
		r, err := e.svc.ReviewPayout(ctx, id)
		if err != nil || r.NextAction != action {
			t.Fatal(action, r.NextAction, r.Note, err)
		}
		if err = e.svc.ApproveStep(ctx, id, e.admin, action, r.Token, "approved"); err != nil {
			t.Fatal(err)
		}
		return r.Token
	}
	approve("create")
	if err := e.svc.DrivePayout(ctx, id); !isPostponed(err) {
		t.Fatal(err)
	}
	off, fee := false, money.Kopecks(10)
	p.task.Autosignable, p.task.Autopayable, p.task.Commission = &off, &off, &fee
	p.task.Status = "accepting"
	p.task.UpdatedAt = e.clk.Now().Add(-time.Hour)
	p.task.HasSettlementActivity = true
	p.task.ActAwaitingCustomer = true
	return e, p, id, approve("sign_act")
}

func TestWorkflowStalePreflightAndLostResponse(t *testing.T) {
	ctx := context.Background()
	e, p, id, _ := approvedAct(t)
	old := p.task
	old.Status = "inwork"
	old.UpdatedAt = old.UpdatedAt.Add(-time.Hour)
	p.preflights = []domain.ProviderTask{old, old, old}
	drive := func() {
		t.Helper()
		if err := e.svc.DrivePayout(ctx, id); !isPostponed(err) {
			t.Fatal(err)
		}
	}
	drive()
	if len(p.actions) != 0 || len(p.preflights) != 0 {
		t.Fatal("stale preflight", p.actions)
	}
	var state string
	if err := e.d.Pool.QueryRow(ctx, "SELECT state FROM rocketwork_operation WHERE payout_id=$1 AND action='sign_act'", id).Scan(&state); err != nil || state != "prepared" {
		t.Fatal(state, err)
	}
	p.reads = []domain.ProviderTask{old, old, old}
	drive()
	if len(p.actions) != 0 {
		t.Fatal(p.actions)
	}
	p.reads = []domain.ProviderTask{old}
	p.preflights = []domain.ProviderTask{old}
	p.loseAction = true
	drive()
	op, err := e.svc.Store.(domain.WorkflowStore).Operation(ctx, id, "sign_act")
	if err != nil || op.State != domain.OperationUncertain || op.Evidence != "dispatch_unconfirmed" {
		t.Fatal("lost response", err)
	}
	if e.svc.ConfirmUnsentAct(ctx, id, e.admin, op.CorrelationID, 77, op.UpdatedAt, "matching time only") == nil {
		t.Fatal("dispatched action eligible for recovery")
	}
	drive()
	if p.actions["sign_act"] != 1 || p.actions["pay"] != 0 {
		t.Fatal(p.actions)
	}
}

func TestWorkflowUnsentActRequiresNewApproval(t *testing.T) {
	ctx := context.Background()
	e, p, id, token := approvedAct(t)
	op := uuid.New()
	at := e.clk.Now()
	if _, err := e.d.Pool.Exec(ctx, "UPDATE rocketwork_workflow SET phase='acceptance', observed_status='inwork' WHERE payout_id=$1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.Pool.Exec(ctx, "INSERT INTO rocketwork_operation (payout_id,action,state,payload_hash,correlation_id,evidence,updated_at) VALUES ($1,'sign_act','uncertain',repeat('a',64),$2,'unconfirmed',$3)", id, op, at.Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	confirm := func(c uuid.UUID, ts time.Time) error {
		return e.svc.ConfirmUnsentAct(ctx, id, e.admin, c, 77, ts, "verified worker log")
	}
	if confirm(uuid.New(), at) == nil || confirm(op, at.Add(-time.Minute)) == nil {
		t.Fatal("unrelated log accepted")
	}
	if r, err := e.svc.ReviewPayout(ctx, id); err != nil || r.NextAction != "" {
		t.Fatal("uncertain action available", err)
	}
	p.task.ActAwaitingCustomer = false
	if confirm(op, at) == nil {
		t.Fatal("missing executor signature")
	}
	p.task.ActAwaitingCustomer = true
	if err := confirm(op, at); err != nil {
		t.Fatal(err)
	}
	if confirm(op, at) == nil {
		t.Fatal("duplicate verification")
	}
	if err := e.svc.DrivePayout(ctx, id); err != nil && !isPostponed(err) {
		t.Fatal(err)
	}
	r, err := e.svc.ReviewPayout(ctx, id)
	if err != nil || r.NextAction != "resume_sign_act" || len(p.actions) != 0 {
		t.Fatal(r.NextAction, r.Note, p.actions, err)
	}
	if e.svc.ApproveStep(ctx, id, e.admin, r.NextAction, token, "old token") == nil {
		t.Fatal("old token accepted")
	}
	if err = e.svc.ApproveStep(ctx, id, e.admin, r.NextAction, r.Token, "new approval"); err != nil {
		t.Fatal(err)
	}
	if err = e.svc.DrivePayout(ctx, id); !isPostponed(err) {
		t.Fatal(err)
	}
	p.task.UpdatedAt = at
	if err = e.svc.DrivePayout(ctx, id); err != nil && !isPostponed(err) {
		t.Fatal(err)
	}
	if p.actions["sign_act"] != 1 || p.actions["pay"] != 0 {
		t.Fatal(p.actions)
	}
}
