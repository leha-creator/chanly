package app

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
)

// LinkCreatedTask reconciles a separately created task without changing the
// evidence of the original rejected POST or authorizing any provider writes.
func (s *Service) LinkCreatedTask(ctx context.Context, id uuid.UUID, taskID int64, admin uuid.UUID, reason string) error {
	store, ok := s.Store.(domain.WorkflowStore)
	provider, live := s.Provider.(domain.TaskProvider)
	if !ok || !live || !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
		return domain.ErrProviderDisabled
	}
	if admin == uuid.Nil || strings.TrimSpace(reason) == "" || taskID <= 0 {
		return domain.ErrInvalidPayout
	}
	w, err := s.rejectedWorkflow(ctx, store, id)
	if err != nil {
		return err
	}
	if w.Terms.CreateOnlyUntil == 0 || w.Terms.CommissionUnlimited {
		return domain.ErrPayoutNotRetryable
	}
	match, found, err := provider.FindTask(ctx, w.ExternalID)
	if err != nil {
		return err
	}
	if !found || match.ID != taskID || match.ExternalID != w.ExternalID {
		return domain.ErrInvalidPayout
	}
	t, err := provider.ReadTask(ctx, taskID)
	if err != nil {
		return err
	}
	if t.ID != taskID || t.Status != "inwork" || t.HasSettlementActivity ||
		t.Autosignable == nil || *t.Autosignable || t.Autopayable == nil || *t.Autopayable ||
		(t.Autocomplete != nil && *t.Autocomplete) || t.Commission == nil || !w.Terms.AllowsCommission(*t.Commission) {
		return domain.ErrInvalidPayout
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		p, current, err := s.lockRejectedAttempt(ctx, store, w)
		if err != nil {
			return err
		}
		binding, err := store.ExecutorBinding(ctx, current.Scope, p.BloggerOrganizationID)
		if err != nil {
			return err
		}
		if err = current.ValidateTask(t, binding); err != nil {
			return err
		}
		now := s.Clock.Now()
		current.TaskID, current.ObservedStatus, current.Phase, current.UpdatedAt = &taskID, t.Status, "reconcile", now
		if err = store.UpdateWorkflow(ctx, current); err != nil {
			return err
		}
		if _, err = p.MarkSent(strconv.FormatInt(taskID, 10), now); err != nil {
			return err
		}
		if err = s.Store.UpdatePayout(ctx, &p); err != nil {
			return err
		}
		return s.Audit.Record(ctx, audit.Entry{Action: "payout.link_created", ObjectType: "payout", ObjectID: id.String(),
			ActorType: audit.ActorAdmin, OrganizationID: &p.BloggerOrganizationID, Reason: &reason,
			Data: map[string]any{"task_id": taskID, "signature_form": t.SignatureForm, "amount_kopecks": p.Amount, "commission_kopecks": *t.Commission, "status": t.Status}})
	})
}
