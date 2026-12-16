package app

import (
	"bytes"
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/job"
)

// EnableManualBatch uses the single-payout rules and audit. Lock in UUID order
// so concurrent overlapping selections cannot deadlock each other.
func (s *Service) EnableManualBatch(ctx context.Context, ids []uuid.UUID, admin uuid.UUID, reason string) error {
	if len(ids) == 0 || len(ids) > 50 || !validDecision(admin, reason) {
		return domain.ErrInvalidPayout
	}
	ordered := slices.Clone(ids)
	slices.SortFunc(ordered, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		for i, id := range ordered {
			if id == uuid.Nil || i > 0 && ordered[i-1] == id {
				return domain.ErrInvalidPayout
			}
			if err := s.EnableManualPayout(ctx, id, admin, reason); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReconcileAdminPayout never drives the workflow or schedules a provider write.
// A verified paid snapshot can settle the local ledger through its usual guard.
func (s *Service) ReconcileAdminPayout(ctx context.Context, id, admin uuid.UUID) error {
	store, ok := s.Store.(domain.WorkflowStore)
	api, live := s.Provider.(domain.TaskProvider)
	if !ok || !live || !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
		return domain.ErrProviderDisabled
	}
	p, err := s.Store.PayoutByID(ctx, id, false)
	if err != nil {
		return err
	}
	if admin == uuid.Nil || p.Method != domain.MethodRocketwork || (p.Status != domain.StatusSent && p.Status != domain.StatusSucceeded) {
		return domain.ErrInvalidPayoutState
	}
	w, err := store.Workflow(ctx, id, false)
	if err != nil {
		return err
	}
	if w.TaskID == nil || w.Scope != *s.Config.ProviderScope || w.Terms.Amount != p.Amount || w.Phase == "legacy" || w.Phase == "canceled" {
		return domain.ErrInvalidPayoutState
	}
	binding, err := store.ExecutorBinding(ctx, w.Scope, p.BloggerOrganizationID)
	if err != nil {
		return err
	}
	t, err := s.readCurrentTask(ctx, api, store, w, binding)
	if err != nil {
		return domain.ErrProviderUnavailable
	}
	if (p.Status == domain.StatusSucceeded && t.Status != "paid") || knownTaskStatus(t.Status) == "unknown" {
		return domain.ErrInvalidPayoutState
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		current, err := s.Store.PayoutByID(ctx, id, true)
		if err != nil {
			return err
		}
		latest, err := store.Workflow(ctx, id, true)
		if err != nil {
			return err
		}
		if current.Status != p.Status || latest.TermsHash != w.TermsHash || latest.Scope != w.Scope || latest.TaskID == nil || *latest.TaskID != t.ID || staleTask(latest, t) {
			return domain.ErrInvalidPayoutState
		}
		if err = s.saveWorkflowDocuments(ctx, store, id, t); err != nil {
			return err
		}
		if err = s.reconcileOperations(ctx, store, latest, t); err != nil {
			return err
		}
		if t.Status == "paid" {
			if err = s.finishWorkflowPayment(ctx, current, latest, t); err != nil {
				if _, waiting := job.PostponedFor(err); !waiting {
					return err
				}
			}
		}
		return s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.reconcile", ObjectType: "payout", ObjectID: id.String(), OrganizationID: &p.BloggerOrganizationID, Data: map[string]any{"admin_id": admin, "task_id": t.ID, "provider_status": t.Status}})
	})
}
