package app

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/ids"
	"github.com/leha-creator/chanly/internal/platform/job"
	"github.com/leha-creator/chanly/internal/platform/money"
)

// RetryRejectedCreate closes only an explicitly rejected, unattached attempt.
// An empty provider lookup alone never authorizes another POST.
func (s *Service) RetryRejectedCreate(ctx context.Context, id, admin uuid.UUID, reason string, amount, fee money.Kopecks) (domain.Payout, error) {
	var next domain.Payout
	store, ok := s.Store.(domain.WorkflowStore)
	provider, live := s.Provider.(domain.TaskProvider)
	if !ok || !live || !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
		return next, domain.ErrProviderDisabled
	}
	if !validDecision(admin, reason) || amount <= 0 || fee < 0 || int64(fee) > math.MaxInt64-int64(amount) {
		return next, domain.ErrInvalidPayout
	}
	w, err := s.rejectedWorkflow(ctx, store, id)
	if err != nil {
		return next, err
	}
	if w.Terms.Amount != amount {
		return next, domain.ErrPayoutNotRetryable
	}
	if _, found, err := provider.FindTask(ctx, w.ExternalID); err != nil {
		return next, err
	} else if found {
		return next, domain.ErrPayoutNotRetryable
	}
	// Do not retire a rejected attempt if the replacement cannot start.
	if !w.Terms.CommissionUnlimited && w.Terms.MaxCommission < fee {
		fee = w.Terms.MaxCommission
	}
	balance, err := s.Provider.GetDepositBalance(ctx)
	if err != nil {
		return next, err
	}
	if balance < amount+fee {
		return next, domain.ErrRetryDeposit
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		p, current, err := s.lockRejectedAttempt(ctx, store, w)
		if err != nil {
			return err
		}
		now := s.Clock.Now()
		// Retire the local workflow. There was no provider task to cancel.
		current.Phase, current.UpdatedAt = "canceled", now
		if err = store.UpdateWorkflow(ctx, current); err != nil {
			return err
		}
		if _, err = p.MarkFailed(domain.FailureProviderError, "create rejected; provider lookup empty", now); err != nil {
			return err
		}
		if err = s.Store.UpdatePayout(ctx, &p); err != nil {
			return err
		}
		// Reload the reconciliation flag maintained by the workflow trigger.
		p, err = s.Store.PayoutByID(ctx, id, true)
		if err != nil {
			return err
		}
		next, err = p.NextAttempt(ids.New(), p.ContractorID, admin, now)
		if err != nil {
			return err
		}
		terms := current.Terms
		terms.CreateOnlyUntil = now.Add(time.Hour).Unix()
		terms.CommissionUnlimited, terms.MaxCommission = false, fee
		if terms.Variables != nil {
			terms.DocumentNumber = "CH-" + next.ID.String()
			terms.DocumentDate = now.In(time.FixedZone("MSK", 3*3600)).Format(time.DateOnly)
		}
		if err = s.Store.InsertPayout(ctx, next); err != nil {
			return err
		}
		manual, e := store.ManualReview(ctx, next.ID)
		if e != nil {
			return e
		}
		if !manual {
			if err = store.EnableManualReview(ctx, next.ID); err != nil {
				return err
			}
		}
		if _, err = store.PrepareWorkflow(ctx, domain.Workflow{PayoutID: next.ID, Scope: current.Scope, Terms: terms, CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		next.ReconciliationRequired = true
		if err = s.Jobs.Enqueue(ctx, job.Job{Kind: KindSendPayout, DedupeKey: SendKey(next.ID), Payload: PayoutPayload{PayoutID: next.ID}, MaxAttempts: SendAttempts}); err != nil {
			return err
		}
		return s.Audit.Record(ctx, audit.Entry{Action: "payout.retry_create_only", ObjectType: "payout", ObjectID: next.ID.String(),
			ActorType: audit.ActorAdmin, OrganizationID: &p.BloggerOrganizationID, Reason: &reason,
			Data: map[string]any{"previous_payout_id": id.String(), "attempt": next.Attempt, "amount_kopecks": amount, "max_commission_kopecks": terms.MaxCommission, "create_only_until": terms.CreateOnlyUntil}})
	})
	if err != nil {
		return domain.Payout{}, err
	}
	return next, nil
}

func (s *Service) rejectedWorkflow(ctx context.Context, store domain.WorkflowStore, id uuid.UUID) (domain.Workflow, error) {
	w, err := store.Workflow(ctx, id, false)
	if err != nil {
		return domain.Workflow{}, err
	}
	if w.Scope != *s.Config.ProviderScope || w.ExternalID != id.String() || w.Phase != "prepared" ||
		w.TaskID != nil {
		return domain.Workflow{}, domain.ErrPayoutNotRetryable
	}
	op, err := store.Operation(ctx, id, "create")
	if err != nil {
		return domain.Workflow{}, err
	}
	if op.State != domain.OperationRejected || op.Evidence != "provider_rejection" || op.PayloadHash != w.TermsHash {
		return domain.Workflow{}, domain.ErrPayoutNotRetryable
	}

	return w, nil
}

func (s *Service) lockRejectedAttempt(ctx context.Context, store domain.WorkflowStore, w domain.Workflow) (domain.Payout, domain.Workflow, error) {
	id, amount := w.PayoutID, w.Terms.Amount
	p, err := s.Store.PayoutByID(ctx, id, true)
	if err != nil {
		return domain.Payout{}, domain.Workflow{}, err
	}
	current, err := store.Workflow(ctx, id, true)
	if err != nil {
		return domain.Payout{}, domain.Workflow{}, err
	}
	if current.Phase != "prepared" || current.TaskID != nil || current.TermsHash != w.TermsHash ||
		current.ObservedStatus != "" || p.Status != domain.StatusCreated || p.Amount != amount ||
		p.ExternalID != "" || p.SentAt != nil || p.CompletedAt != nil || !p.ReconciliationRequired {
		return domain.Payout{}, domain.Workflow{}, domain.ErrPayoutNotRetryable
	}
	latest, err := s.Store.LatestPayout(ctx, p.PlacementID, true)
	if err != nil {
		return domain.Payout{}, domain.Workflow{}, err
	}
	if latest.ID != id {
		return domain.Payout{}, domain.Workflow{}, domain.ErrPayoutNotRetryable
	}
	info, err := s.Placements.Info(ctx, p.PlacementID)
	if err != nil {
		return domain.Payout{}, domain.Workflow{}, err
	}
	if info.Status != domain.PlacementStatusAccepted || info.BloggerOrgID != p.BloggerOrganizationID || info.PayoutAmount != amount {
		return domain.Payout{}, domain.Workflow{}, domain.ErrPlacementState
	}

	return p, current, nil
}
