package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
)

const resumeAct = "resume_sign_act"
const unsentEvidence = "verified_preflight_block"

func verifiedUnsentAct(o domain.WorkflowOperation) bool {
	return o.Action == "sign_act" && o.State == domain.OperationRejected && o.Evidence == unsentEvidence
}

func nextWorkflowAction(ctx context.Context, store domain.WorkflowStore, w domain.Workflow, t domain.ProviderTask) (string, error) {
	action := domain.NextTaskAction(t)
	if action != "sign_act" {
		return action, nil
	}
	original, err := store.Operation(ctx, w.PayoutID, action)
	if errors.Is(err, domain.ErrNotFound) {
		return action, nil
	}
	if err != nil {
		return "", err
	}
	if verifiedUnsentAct(original) {
		return resumeAct, nil
	}
	return action, nil
}

// ConfirmUnsentAct is an operator attestation restricted to legacy preflight
// failures. It does not enqueue work, reuse an approval or issue a PATCH.
func (s *Service) ConfirmUnsentAct(ctx context.Context, id, admin, correlation uuid.UUID, taskID int64, blockedAt time.Time, reason string) error {
	store, ok := s.Store.(domain.WorkflowStore)
	api, live := s.Provider.(domain.TaskProvider)
	if !ok || !live || !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
		return domain.ErrProviderDisabled
	}
	if !validDecision(admin, reason) || correlation == uuid.Nil || taskID <= 0 || blockedAt.IsZero() {
		return domain.ErrInvalidPayout
	}
	p, err := s.Store.PayoutByID(ctx, id, false)
	if err != nil {
		return err
	}
	w, err := store.Workflow(ctx, id, false)
	if err != nil {
		return err
	}
	if p.Status != domain.StatusSent || p.Method != domain.MethodRocketwork || w.Scope != *s.Config.ProviderScope || w.TaskID == nil || *w.TaskID != taskID || w.Phase != "acceptance" || !w.Terms.ActRequired || w.Terms.Amount != p.Amount {
		return domain.ErrInvalidPayoutState
	}
	op, err := store.Operation(ctx, id, "sign_act")
	if err != nil {
		return err
	}
	// Only the old implementation recorded preflight failures as unconfirmed.
	// A timeout, missing outbound entry or unchanged task alone never suffices.
	if op.State != domain.OperationUncertain || op.CorrelationID != correlation || op.Evidence != "unconfirmed" || op.Diagnostic != "" || blockedAt.After(op.UpdatedAt) || op.UpdatedAt.Sub(blockedAt) > time.Second {
		return domain.ErrInvalidPayoutState
	}
	approval, err := store.StepApproval(ctx, id, "sign_act")
	if err != nil {
		return err
	}
	if approval.TaskID != taskID || approval.ProviderStatus != "accepting" || approval.ApprovedAt.After(blockedAt) {
		return domain.ErrInvalidPayoutState
	}
	b, err := store.ExecutorBinding(ctx, w.Scope, p.BloggerOrganizationID)
	if err != nil {
		return err
	}
	first, err := s.readCurrentTask(ctx, api, store, w, b)
	if err != nil {
		return err
	}
	if first.Status != "accepting" || first.UpdatedAt.IsZero() || !first.ActAwaitingCustomer || !reviewableTask(w, first) || approval.Commission != int64(*first.Commission) {
		return domain.ErrInvalidPayoutState
	}
	second, err := s.readCurrentTask(ctx, api, store, w, b)
	if err != nil {
		return err
	}
	if !sameTaskForWrite(first, second) {
		return domain.ErrInvalidPayoutState
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		locked, err := s.Store.PayoutByID(ctx, id, true)
		if err != nil {
			return err
		}
		current, err := store.Workflow(ctx, id, true)
		if err != nil {
			return err
		}
		manual, err := store.ManualReview(ctx, id)
		if err != nil {
			return err
		}
		if !manual || locked.Status != domain.StatusSent || locked.Amount != p.Amount || current.TaskID == nil || *current.TaskID != taskID || current.Scope != w.Scope || current.TermsHash != w.TermsHash || current.Phase != w.Phase || staleTask(current, second) {
			return domain.ErrInvalidPayoutState
		}
		for _, action := range []string{"pay", "cancel", resumeAct} {
			if _, e := store.Operation(ctx, id, action); !errors.Is(e, domain.ErrNotFound) {
				return domain.ErrInvalidPayoutState
			}
			if _, e := store.StepApproval(ctx, id, action); !errors.Is(e, domain.ErrNotFound) {
				return domain.ErrInvalidPayoutState
			}
		}
		op.Evidence = unsentEvidence
		op.Diagnostic = "Сверка журнала подтвердила остановку до отправки запроса на подпись."
		op.UpdatedAt = s.Clock.Now()
		changed, err := store.TransitionOperation(ctx, op, domain.OperationRejected)
		if err != nil {
			return err
		}
		if !changed {
			return domain.ErrInvalidPayoutState
		}
		s.rememberTask(&current, second)
		current.UpdatedAt = op.UpdatedAt
		if err = store.UpdateWorkflow(ctx, current); err != nil {
			return err
		}
		return s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.confirm_unsent_act", ObjectType: "payout", ObjectID: id.String(), OrganizationID: &p.BloggerOrganizationID, Reason: &reason, Data: map[string]any{"admin_id": admin, "task_id": taskID, "correlation_id": correlation, "preflight_blocked_at": blockedAt, "provider_updated_at": second.UpdatedAt}})
	})
}
