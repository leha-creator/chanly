package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
)

func (s *Service) canSwitch(p domain.Payout, w domain.Workflow) bool {
	if p.Method != domain.MethodRocketwork || p.Status.Final() || !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
		return false
	}
	if w.PayoutID == uuid.Nil {
		return p.Status == domain.StatusCreated && p.ExternalID == "" && !p.ReconciliationRequired
	}
	return w.Scope == *s.Config.ProviderScope && w.Terms.CreateOnlyUntil == 0 &&
		(w.Phase == "prepared" || w.Phase == "agreement" || w.Phase == "acceptance" || w.Phase == "reconcile") &&
		w.ObservedStatus != "paid" && w.ObservedStatus != "paying" && w.ObservedStatus != "canceled"
}

// EnableManualPayout serializes with the worker's claim on the same payout.
// Once a write has been claimed its outcome must be reconciled first.
func (s *Service) EnableManualPayout(ctx context.Context, id, admin uuid.UUID, reason string) error {
	if !validDecision(admin, reason) {
		return domain.ErrInvalidPayout
	}
	store, ok := s.Store.(domain.WorkflowStore)
	if !ok {
		return domain.ErrProviderDisabled
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		p, err := s.Store.PayoutByID(ctx, id, true)
		if err != nil {
			return err
		}
		w, err := store.Workflow(ctx, id, true)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if !s.canSwitch(p, w) {
			return domain.ErrInvalidPayoutState
		}
		if w.PayoutID != uuid.Nil {
			for _, action := range reviewActions {
				op, e := store.Operation(ctx, id, action)
				if errors.Is(e, domain.ErrNotFound) {
					continue
				}
				if e != nil {
					return e
				}
				if op.State == domain.OperationInFlight || op.State == domain.OperationUncertain {
					return domain.ErrInvalidPayoutState
				}
			}
		}
		if err = store.EnableManualReview(ctx, id); err != nil {
			return err
		}
		return s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.enable_manual", ObjectType: "payout", ObjectID: id.String(), OrganizationID: &p.BloggerOrganizationID, Reason: &reason, Data: map[string]any{"admin_id": admin, "attempt": p.Attempt, "amount_kopecks": p.Amount}})
	})
}

var reviewActions = []string{"create", "complete", "sign_act", resumeAct, "pay", "cancel"}

func (r *Review) depositWait(ctx context.Context, store domain.WorkflowStore) error {
	msg, err := store.DepositWait(ctx, SendKey(r.Payout.ID))
	if err != nil {
		return err
	}
	// Never expose arbitrary job errors or request bodies to the browser.
	var available, required int64
	if n, e := fmt.Sscanf(msg, "rocketwork deposit is insufficient: deposit %d < %d", &available, &required); e == nil && n == 2 && required > available && required > 0 {
		r.DepositAvailable, r.DepositRequired = &available, &required
		r.Note = "Недостаточно средств на депозите Рокет Ворк. Воркер проверит баланс повторно."
	}
	return nil
}

func stepDiagnostic(op domain.WorkflowOperation) string {
	if op.State == domain.OperationPrepared && op.Action != "create" {
		return "Запрос ещё не отправлен. Перед отправкой повторно проверим статус сделки."
	}
	switch op.State {
	case domain.OperationRejected:
		if op.Diagnostic != "" {
			return op.Diagnostic
		}
		return "Рокет Ворк отклонил запрос. Исходный текст ошибки не сохранился."
	case domain.OperationUncertain:
		if op.Diagnostic != "" {
			return op.Diagnostic + " · Результат не подтверждён. Повтор заблокирован до сверки."
		}
		return "Результат запроса не подтверждён. Повтор заблокирован до сверки с Рокет Ворк."
	case domain.OperationInFlight:
		return "Запрос уже передан на выполнение. Дождитесь сверки результата."
	}
	return ""
}
