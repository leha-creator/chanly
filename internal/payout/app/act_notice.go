package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
)

// NotifyPendingActs also covers tasks which reached the signing stage before deployment.
// Read the provider without driving any approval or payment step.
func (s *Service) NotifyPendingActs(ctx context.Context) error {
	if !s.Config.ProviderEnabled || s.Config.ProviderScope == nil {
		return nil
	}
	store, ok := s.Store.(domain.WorkflowStore)
	if !ok {
		return domain.ErrProviderDisabled
	}
	provider, ok := s.Provider.(domain.TaskProvider)
	if !ok {
		return domain.ErrProviderDisabled
	}
	ids, err := store.PendingActNotices(ctx, *s.Config.ProviderScope)
	if err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.queueActNotice(ctx, store, provider, id); err != nil {
			s.log.WarnContext(ctx, "act notice deferred", "payout_id", id)
			failures = append(failures, fmt.Errorf("act notice %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

func (s *Service) needsAct(p domain.Payout, w domain.Workflow, signingURL string) bool {
	// A provider read may supply the first link for an existing task.
	w.Documents.AcceptanceSigningURL = signingURL
	return p.Status == domain.StatusSent && w.TaskID != nil && s.viewOfWorkflow(w, p).NextAction == "sign_act"
}

func (s *Service) queueActNotice(ctx context.Context, store domain.WorkflowStore, provider domain.TaskProvider, id uuid.UUID) error {
	p, err := s.Store.PayoutByID(ctx, id, false)
	if err != nil {
		return err
	}
	w, err := store.Workflow(ctx, id, false)
	if err != nil {
		return err
	}
	if w.Documents.ActNoticeQueued || p.Status != domain.StatusSent || w.TaskID == nil || w.Scope != *s.Config.ProviderScope || w.ObservedStatus != "inwork" || !w.Terms.ActRequired {
		return nil
	}
	b, err := store.ExecutorBinding(ctx, w.Scope, p.BloggerOrganizationID)
	if err != nil {
		return err
	}
	task, err := s.readCurrentTask(ctx, provider, store, w, b)
	if err != nil {
		return err
	}
	// ExecutorSigned records the agreement signature. The act has its own signing
	// URL and moves to accepting when the executor has signed it.
	if task.Status != "inwork" || task.Documents.AcceptanceSigningURL == "" {
		return nil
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
		if latest.Documents.ActNoticeQueued || !s.needsAct(current, latest, task.Documents.AcceptanceSigningURL) || *latest.TaskID != task.ID || staleTask(latest, task) {
			return nil
		}
		docs, err := latest.Documents.Merge(domain.PayoutDocuments{AcceptanceSigningURL: task.Documents.AcceptanceSigningURL})
		if err != nil {
			return err
		}
		// Only the cabinet receives the signing URL through the authenticated payout API.
		if err = s.Notifier.Notify(ctx, domain.Notice{Template: domain.NoticeActRequired, OrganizationID: current.BloggerOrganizationID, ObjectID: id, Data: map[string]any{"amount": int64(current.Amount)}}); err != nil {
			return err
		}
		docs.ActNoticeQueued = true
		latest.Documents, latest.UpdatedAt = docs, s.Clock.Now()
		return store.UpdateWorkflow(ctx, latest)
	})
}

// ActPending is checked again by the MAX worker on each delivery attempt.
func (s *Service) ActPending(ctx context.Context, id, org uuid.UUID) (bool, error) {
	p, err := s.Store.PayoutByID(ctx, id, false)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if p.BloggerOrganizationID != org || p.Status != domain.StatusSent {
		return false, nil
	}
	v, err := s.workflowView(ctx, p)
	return v != nil && v.NextAction == "sign_act", err
}
