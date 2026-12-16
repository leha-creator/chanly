package app

import (
	"context"
	"errors"

	"github.com/leha-creator/chanly/internal/payout/domain"
)

const taskReadAttempts = 3

// Ignore stale replicas, including a missing revision after a dated response.
// A confirmed milestone cannot be undone by a new read of an earlier stage.
func staleTask(w domain.Workflow, t domain.ProviderTask) bool {
	if at := w.Documents.ProviderUpdatedAt; at != nil && (t.UpdatedAt.Before(*at) || (t.UpdatedAt.Equal(*at) && w.ObservedStatus != t.Status)) {
		return true
	}
	return earlierStage(w.ObservedStatus, t.Status)
}

func earlierStage(previous, next string) bool {
	rank := func(s string) int {
		switch s {
		case "draft":
			return 1
		case "inwork":
			return 2
		case "accepting":
			return 3
		case "completed":
			return 4
		case "paying":
			return 5
		case "paid":
			return 6
		}
		return 0
	}
	return rank(next) > 0 && rank(next) < rank(previous)
}

func (s *Service) rememberTask(w *domain.Workflow, t domain.ProviderTask) {
	now := s.Clock.Now().UTC()
	w.Documents.CheckedAt = &now
	if w.ObservedStatus != knownTaskStatus(t.Status) || w.Documents.StageSince == nil {
		since := now
		if !t.UpdatedAt.IsZero() && !t.UpdatedAt.After(now) {
			since = t.UpdatedAt.UTC()
		}
		w.Documents.StageSince = &since
	}
	if t.Commission != nil && *t.Commission >= 0 {
		fee := int64(*t.Commission)
		w.Documents.Commission = &fee
	}
	if t.Status == "paid" && t.ExecutorAmount != nil && *t.ExecutorAmount == t.Amount && t.RetainedTax != nil && *t.RetainedTax >= 0 && *t.RetainedTax <= t.Amount {
		tax := int64(*t.RetainedTax)
		w.Documents.RetainedTax = &tax
	}
	w.ObservedStatus = knownTaskStatus(t.Status)
	if !t.UpdatedAt.IsZero() {
		at := t.UpdatedAt.UTC()
		w.Documents.ProviderUpdatedAt = &at
	}
}

func (s *Service) readCurrentTask(ctx context.Context, api domain.TaskProvider, store domain.WorkflowStore, w domain.Workflow, b domain.ExecutorBinding) (domain.ProviderTask, error) {
	// Before provider timestamps were recorded a stale read could overwrite
	// observed_status. An approval still proves the stage seen by the reviewer.
	floor := w.ObservedStatus
	for _, action := range []string{"pay", "sign_act"} {
		a, err := store.StepApproval(ctx, w.PayoutID, action)
		if err == nil && (floor == "" || earlierStage(a.ProviderStatus, floor)) {
			floor = a.ProviderStatus
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.ProviderTask{}, err
		}
	}
	for i := 0; i < taskReadAttempts; i++ {
		t, err := api.ReadTask(ctx, *w.TaskID)
		if err != nil {
			return domain.ProviderTask{}, err
		}
		if err = w.ValidateTask(t, b); err != nil {
			return domain.ProviderTask{}, err
		}
		if !staleTask(w, t) && !earlierStage(floor, t.Status) {
			return t, nil
		}
		s.log.WarnContext(ctx, "rocketwork stale task ignored", "payout_id", w.PayoutID, "status", knownTaskStatus(t.Status), "provider_updated_at", t.UpdatedAt)
	}
	return domain.ProviderTask{}, s.workflowWait("inconsistent provider snapshots")
}

func sameValue[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// Documents can change independently. Identity, money and signing policy cannot.
func sameTaskForWrite(a, b domain.ProviderTask) bool {
	return a.ID == b.ID && a.ExternalID == b.ExternalID && a.Status == b.Status && a.Type == b.Type &&
		a.UpdatedAt.Equal(b.UpdatedAt) && a.ExecutorID == b.ExecutorID && a.ExecutorINN == b.ExecutorINN &&
		a.Amount == b.Amount && sameValue(a.Commission, b.Commission) && a.EmploymentKind == b.EmploymentKind &&
		a.SignatureForm == b.SignatureForm && a.DocumentNumber == b.DocumentNumber && a.DocumentDate == b.DocumentDate &&
		a.PeriodFrom == b.PeriodFrom && a.PeriodTo == b.PeriodTo && sameValue(a.TaxRetention, b.TaxRetention) &&
		sameValue(a.ActRequired, b.ActRequired) && sameValue(a.Autosignable, b.Autosignable) &&
		sameValue(a.Autopayable, b.Autopayable) && sameValue(a.Autocomplete, b.Autocomplete) &&
		sameValue(a.ExecutorSigned, b.ExecutorSigned) && sameValue(a.CustomerSigned, b.CustomerSigned) &&
		a.ActAwaitingCustomer == b.ActAwaitingCustomer && a.HasSettlementActivity == b.HasSettlementActivity
}
