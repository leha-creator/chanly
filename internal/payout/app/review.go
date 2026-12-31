package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/audit"
	"github.com/leha-creator/chanly/internal/platform/job"
)

type StepView struct {
	Diagnostic    string
	Action, State string
	UpdatedAt     *time.Time
	Approval      *domain.StepApproval
}

type Review struct {
	ExecutorActURL                                      string
	releaseRevision                                     int64
	CanEnableAutomatic, CanEnableManual, CanRetryCreate bool
	DepositAvailable, DepositRequired                   *int64
	Payout                                              domain.Payout
	Workflow                                            domain.Workflow
	Manual                                              bool
	Status, NextAction, Token, Note, SignatureForm      string
	Commission                                          *int64
	Steps                                               []StepView
}

func (s *Service) ReviewDefault(ctx context.Context) (bool, int64, error) {
	store, ok := s.Store.(domain.ReviewStore)
	if !ok {
		return false, 0, domain.ErrProviderDisabled
	}
	return store.ReviewDefault(ctx)
}

func validDecision(admin uuid.UUID, reason string) bool {
	return admin != uuid.Nil && strings.TrimSpace(reason) != "" && utf8.RuneCountInString(reason) <= 1000
}

func (s *Service) ChangeReviewDefault(ctx context.Context, admin uuid.UUID, manual bool, revision int64, reason string) error {
	if !validDecision(admin, reason) {
		return domain.ErrInvalidPayout
	}
	store, ok := s.Store.(domain.ReviewStore)
	if !ok || s.Config.ProviderScope == nil || !s.Config.ProviderEnabled {
		return domain.ErrProviderDisabled
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := store.SetReviewDefault(ctx, manual, revision); err != nil {
			return err
		}
		return s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: "payout.review_mode", ObjectType: "payout", ObjectID: "registry", Reason: &reason, Data: map[string]any{"manual": manual, "revision": revision + 1, "admin_id": admin}})
	})
}

// ReviewPayout only reads provider data. No workflow is advanced by opening a card.
func (s *Service) ReviewPayout(ctx context.Context, id uuid.UUID) (Review, error) {
	p, err := s.Store.PayoutByID(ctx, id, false)
	if err != nil {
		return Review{}, err
	}
	r := Review{Payout: p}
	if p.Method != domain.MethodRocketwork {
		return r, nil
	}
	store, ok := s.Store.(domain.WorkflowStore)
	if !ok {
		return r, domain.ErrProviderDisabled
	}
	r.Manual, r.releaseRevision, err = store.ReviewMode(ctx, id)
	if err != nil {
		return r, err
	}
	if p.Status == domain.StatusSucceeded {
		fee := int64(p.ProviderFee)
		r.Commission = &fee
	}
	w, err := store.Workflow(ctx, id, false)
	if errors.Is(err, domain.ErrNotFound) {
		if !p.Status.Final() {
			failure, e := store.PreparationFailure(ctx, id)
			if e != nil {
				return r, e
			}
			switch failure {
			case "act_row":
				r.Note = "Не удалось сформировать акт. Проверьте ссылку на публикацию и данные канала. Автоматические попытки остановлены."
			case "failed":
				r.Note = "Ошибка подготовки условий сделки. Автоматические попытки остановлены. Проверьте задание отправки выплаты."
			default:
				r.Note = "Ожидается подготовка условий сделки."
			}
			r.CanEnableManual = !r.Manual && s.canSwitch(p, w)
			if err = r.depositWait(ctx, store); err != nil {
				return r, err
			}
		}
		return r, nil
	}
	if err != nil {
		return r, err
	}
	r.Workflow = w
	if r.Commission == nil {
		r.Commission = w.Documents.Commission
	}
	r.Status = w.ObservedStatus
	r.SignatureForm = w.Terms.SignatureForm
	if w.Terms.CreateOnlyUntil != 0 {
		r.Manual = true
	}
	busy := false
	rejected := false
	resumeAvailable := false
	rejectedCreate := false
	for _, action := range reviewActions {
		step := StepView{Action: action, State: "waiting"}
		op, e := store.Operation(ctx, id, action)
		if e == nil {
			step.State = string(op.State)
			rejected = rejected || op.State == domain.OperationRejected
			step.Diagnostic = stepDiagnostic(op)
			if verifiedUnsentAct(op) {
				resumeAvailable = true
				step.State = "not_sent"
			}
			if action == "create" && op.State == domain.OperationRejected && op.Evidence == "provider_rejection" && op.PayloadHash == w.TermsHash {
				rejectedCreate = true
			}
			step.UpdatedAt = &op.UpdatedAt
			if op.State == domain.OperationUncertain || op.State == domain.OperationInFlight {
				busy = true
			}
		} else if !errors.Is(e, domain.ErrNotFound) {
			return r, e
		}
		if action == "create" && w.TaskID != nil && step.State == "rejected" {
			step.State = "linked"
		}
		if action == resumeAct && !resumeAvailable && step.State == "waiting" {
			continue
		}
		if (action == "cancel" || (action == "complete" && w.Terms.ActRequired)) && step.State == "waiting" {
			continue
		}
		a, e := store.StepApproval(ctx, id, action)
		if e == nil {
			step.Approval = &a
		} else if !errors.Is(e, domain.ErrNotFound) {
			return r, e
		}
		r.Steps = append(r.Steps, step)
	}
	if p.Status.Final() || w.Phase == "canceled" || w.Phase == "cancel_requested" {
		return r, nil
	}
	if s.Config.ProviderScope == nil || !s.Config.ProviderEnabled || w.Scope != *s.Config.ProviderScope || w.Phase == "legacy" {
		r.Note = "Сделка недоступна для согласования в текущем окружении."
		return r, nil
	}
	r.CanEnableManual = !r.Manual && !busy && s.canSwitch(p, w)
	if rejectedCreate && !busy && w.TaskID == nil && w.Phase == "prepared" && w.ExternalID == id.String() && w.ObservedStatus == "" &&
		p.Status == domain.StatusCreated && p.ExternalID == "" && p.SentAt == nil && p.CompletedAt == nil && p.ReconciliationRequired && p.Amount == w.Terms.Amount {
		r.CanRetryCreate = true
		r.Note = "Перед повтором проверим, нет ли сделки в Рокет Ворк. Новая попытка останется в ручном режиме."
		return r, nil
	}
	if p.Status == domain.StatusCreated && w.TaskID == nil && !busy {
		if err = r.depositWait(ctx, store); err != nil {
			return r, err
		}
	}
	action := "create"
	if w.TaskID != nil {
		api, ok := s.Provider.(domain.TaskProvider)
		if !ok {
			return r, domain.ErrProviderDisabled
		}
		b, e := store.ExecutorBinding(ctx, w.Scope, p.BloggerOrganizationID)
		if e != nil {
			return r, e
		}
		t, e := s.readCurrentTask(ctx, api, store, w, b)
		if e != nil {
			r.Note = "Не удалось сверить сделку с Рокет Ворк. Действия заблокированы."
			return r, nil
		}
		if docs, e := w.Documents.Merge(t.Documents); e == nil {
			r.Workflow.Documents = docs
			// Keep the stored revision for the optimistic approval check.
			snapshot := r.Workflow
			s.rememberTask(&snapshot, t)
			r.Workflow.Documents.CheckedAt = snapshot.Documents.CheckedAt
			r.Workflow.Documents.StageSince = snapshot.Documents.StageSince
			r.Workflow.Documents.RetainedTax = snapshot.Documents.RetainedTax
		}
		r.Status = knownTaskStatus(t.Status)
		r.SignatureForm = t.SignatureForm
		if t.Commission != nil {
			fee := int64(*t.Commission)
			r.Commission = &fee
		}
		if w.Terms.ActRequired && t.Status == "inwork" {
			r.Note = "Ожидается подпись исполнителя на акте. После подписания обновите карточку."
			if busy || !reviewableTask(w, t) {
				r.Note = "Ожидается подпись исполнителя. До передачи ссылки нужна сверка сделки с Рокет Ворк."
			} else if docs, err := (domain.PayoutDocuments{}).Merge(t.Documents); err == nil {
				r.ExecutorActURL = docs.AcceptanceSigningURL
			}
			return r, nil
		}
		action, e = nextWorkflowAction(ctx, store, w, t)
		if e != nil {
			return r, e
		}
		if action == resumeAct {
			if !t.ActAwaitingCustomer {
				r.Note = "Требуется сверка подписи исполнителя и статуса акта."
				return r, nil
			}
			r.Note = "При сверке подтверждено, что запрос не отправлялся. Для подписи заказчика нужно новое согласование. Оплата согласуется отдельно."
		}
		if r.Manual && action != "" && !reviewableTask(w, t) {
			r.Note = "Проверьте комиссию и настройки автоматических действий сделки."
			return r, nil
		}
	} else if w.Terms.CreateOnlyUntil != 0 {
		if s.Clock.Now().Unix() >= w.Terms.CreateOnlyUntil {
			r.Note = "Срок допуска на создание истёк. Нужна ручная сверка."
		} else if r.Note == "" {
			r.Note = "Создание сделки разрешено. Ожидается результат от Рокет Ворк."
		}
		return r, nil
	}
	if !r.Manual {
		return r, nil
	}
	if busy || action == "" {
		r.Note = "Ожидается подтверждение от Рокет Ворк."
		return r, nil
	}
	for _, step := range r.Steps {
		if step.Action != action {
			continue
		}
		if step.State == "rejected" {
			r.Note = "Рокет Ворк отклонил операцию. Нужна ручная сверка."
			return r, nil
		}
		if step.Approval != nil && r.Commission != nil && step.Approval.Commission != *r.Commission {
			r.Note = "Комиссия изменилась после согласования. Нужна ручная сверка."
			return r, nil
		}
		if step.Approval != nil || (step.State != "prepared" && step.State != "waiting") {
			r.Note = "Шаг уже согласован или выполняется. Обновите данные позже."
			return r, nil
		}
	}
	if w.Terms.Autosignable || w.Terms.Autocomplete || w.Terms.Autopayable || !w.Terms.ActRequired {
		r.Note = "Условия сделки не позволяют разделить операции."
		return r, nil
	}
	r.CanEnableAutomatic = s.canSwitch(p, w) && w.Phase != "reconcile" && !rejected &&
		action != resumeAct && !resumeAvailable && p.Amount == w.Terms.Amount
	r.NextAction = action
	a := r.approval()
	r.Token = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%s/%d/%s/%s/%d", id, r.releaseRevision, w.TermsHash, a.TaskID, action, a.ProviderStatus, a.Commission))))
	return r, nil
}

func reviewableTask(w domain.Workflow, t domain.ProviderTask) bool {
	return t.Commission != nil && w.Terms.AllowsCommission(*t.Commission) &&
		t.Autosignable != nil && !*t.Autosignable && t.Autopayable != nil && !*t.Autopayable &&
		(t.Autocomplete == nil || !*t.Autocomplete)
}

func (r Review) approval() domain.StepApproval {
	a := domain.StepApproval{PayoutID: r.Payout.ID, Action: r.NextAction, ProviderStatus: r.Status}
	if r.Workflow.TaskID != nil {
		a.TaskID = *r.Workflow.TaskID
	}
	if r.Commission != nil {
		a.Commission = *r.Commission
	}
	return a
}

func (s *Service) ApproveStep(ctx context.Context, id, admin uuid.UUID, action, token, reason string) error {
	return s.decidePayout(ctx, id, admin, action, token, reason, false)
}

func (s *Service) EnableAutomaticPayout(ctx context.Context, id, admin uuid.UUID, action, token, reason string) error {
	return s.decidePayout(ctx, id, admin, action, token, reason, true)
}

func (s *Service) decidePayout(ctx context.Context, id, admin uuid.UUID, action, token, reason string, automatic bool) error {
	if !validDecision(admin, reason) {
		return domain.ErrInvalidPayout
	}
	r, err := s.ReviewPayout(ctx, id)
	if err != nil {
		return err
	}
	if action == "" || action != r.NextAction || token == "" || token != r.Token || !r.Manual || (automatic && !r.CanEnableAutomatic) {
		return domain.ErrInvalidPayoutState
	}
	store := s.Store.(domain.WorkflowStore)
	a := r.approval()
	a.ApprovedAt, a.AdminID = s.Clock.Now(), admin
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		p, err := s.Store.PayoutByID(ctx, id, true)
		if err != nil {
			return err
		}
		w, err := store.Workflow(ctx, id, true)
		if err != nil {
			return err
		}
		manual, revision, err := store.ReviewMode(ctx, id)
		if err != nil {
			return err
		}
		if !manual || revision != r.releaseRevision || p.Amount != r.Payout.Amount ||
			!sameValue(w.TaskID, r.Workflow.TaskID) || p.Status.Final() || p.Status != r.Payout.Status ||
			w.TermsHash != r.Workflow.TermsHash || w.Phase != r.Workflow.Phase || w.ObservedStatus != r.Workflow.ObservedStatus ||
			!sameValue(w.Documents.ProviderUpdatedAt, r.Workflow.Documents.ProviderUpdatedAt) {
			return domain.ErrInvalidPayoutState
		}
		op, err := store.Operation(ctx, id, action)
		if err == nil && op.State != domain.OperationPrepared {
			return domain.ErrInvalidPayoutState
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		event := "payout.approve_step"
		key := PollPayoutKey(id) + ":approved:" + action
		data := map[string]any{"step": action, "task_id": a.TaskID, "amount_kopecks": p.Amount, "commission_kopecks": a.Commission, "admin_id": admin}
		if automatic {
			if _, e := store.StepApproval(ctx, id, action); !errors.Is(e, domain.ErrNotFound) {
				if e != nil {
					return e
				}
				return domain.ErrInvalidPayoutState
			}
			for _, name := range reviewActions {
				o, e := store.Operation(ctx, id, name)
				if errors.Is(e, domain.ErrNotFound) {
					continue
				}
				if e != nil {
					return e
				}
				if o.State == domain.OperationInFlight || o.State == domain.OperationUncertain || o.State == domain.OperationRejected {
					return domain.ErrInvalidPayoutState
				}
			}
			if err = store.EnableAutomaticReview(ctx, id, revision); err != nil {
				return err
			}
			event = "payout.enable_automatic"
			data["revision"] = revision + 1
			key = fmt.Sprintf("%s:automatic:%d", PollPayoutKey(id), revision+1)
		} else if err = store.AddStepApproval(ctx, a); err != nil {
			return err
		}
		if err = s.Audit.Record(ctx, audit.Entry{ActorType: audit.ActorAdmin, Action: event, ObjectType: "payout", ObjectID: id.String(), OrganizationID: &p.BloggerOrganizationID, Reason: &reason, Data: data}); err != nil {
			return err
		}
		return s.Jobs.Enqueue(ctx, job.Job{Kind: KindPollPayout, DedupeKey: key, Payload: PayoutPayload{PayoutID: id}, RunAt: a.ApprovedAt, MaxAttempts: PollAttempts})
	})
}

// Approvals are immutable and can only authorize the corresponding operation.
// The operation CAS still serializes workers, webhook deliveries and retries.
func stepAllowed(ctx context.Context, store domain.WorkflowStore, w domain.Workflow, t domain.ProviderTask, action string) (bool, error) {
	if action == "cancel" {
		return w.Terms.CreateOnlyUntil == 0, nil
	}
	if action == "create" && w.Terms.CreateOnlyUntil != 0 {
		return w.TaskID == nil, nil
	}
	manual, err := store.ManualReview(ctx, w.PayoutID)
	if err != nil {
		return false, err
	}
	if action == resumeAct && (!manual || !t.ActAwaitingCustomer) {
		return false, domain.ErrInvalidPayoutState
	}
	if !manual && w.Terms.CreateOnlyUntil == 0 {
		return true, nil
	}
	a, err := store.StepApproval(ctx, w.PayoutID, action)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if action == "create" {
		return w.TaskID == nil && a.TaskID == 0, nil
	}
	expected, err := nextWorkflowAction(ctx, store, w, t)
	if err != nil {
		return false, err
	}
	if !reviewableTask(w, t) || w.TaskID == nil || a.TaskID != *w.TaskID || a.TaskID != t.ID || a.ProviderStatus != t.Status || a.Commission != int64(*t.Commission) || action != expected {
		return false, domain.ErrInvalidPayoutState
	}
	return true, nil
}
