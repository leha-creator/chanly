package httpapi

import (
	"context"
	"math"

	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/money"
)

func (h *Handlers) GetPayoutReviewMode(ctx context.Context, _ apigen.GetPayoutReviewModeRequestObject) (apigen.GetPayoutReviewModeResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.GetPayoutReviewMode")
	if err != nil {
		return nil, err
	}
	manual, revision, err := h.svc.ReviewDefault(ctx)
	if err != nil {
		return nil, adminError(err)
	}
	return apigen.GetPayoutReviewMode200JSONResponse{Manual: manual, Revision: revision}, nil
}

func (h *Handlers) SetPayoutReviewMode(ctx context.Context, req apigen.SetPayoutReviewModeRequestObject) (apigen.SetPayoutReviewModeResponseObject, error) {
	ctx, principal, err := h.senior(ctx, "Admin.SetPayoutReviewMode")
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b == nil || (b.Mode != "manual" && b.Mode != "automatic") {
		return nil, apperr.Validation("mode", "invalid")
	}
	if err = h.svc.ChangeReviewDefault(ctx, principal.UserID, b.Mode == "manual", b.Revision, b.Reason); err != nil {
		return nil, adminError(err)
	}
	return apigen.SetPayoutReviewMode204Response{}, nil
}

func (h *Handlers) GetPayoutReview(ctx context.Context, req apigen.GetPayoutReviewRequestObject) (apigen.GetPayoutReviewResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.GetPayoutReview")
	if err != nil {
		return nil, err
	}
	r, err := h.svc.ReviewPayout(ctx, req.Id)
	if err != nil {
		return nil, adminError(err)
	}
	items, err := h.svc.PlacementPayoutItem(ctx, r.Payout)
	if err != nil {
		return nil, err
	}
	if view := items[0].Workflow; view != nil {
		if r.SignatureForm != "" && r.Workflow.Phase != "legacy" && view.ProviderStatus != "unknown" {
			view.Documents = r.Workflow.Documents
		}
		// Only the freshly verified executor act link is available to a senior.
		view.Documents.AgreementSigningURL = ""
		view.Documents.AcceptanceSigningURL = r.ExecutorActURL
		view.Documents.ManualFormURL = ""
	}
	out, err := h.adminPayouts(ctx, items)
	if err != nil {
		return nil, err
	}
	w := r.Workflow
	v := apigen.GetPayoutReview200JSONResponse{Payout: out[0], Manual: r.Manual, CanEnableManual: r.CanEnableManual, CanEnableAutomatic: &r.CanEnableAutomatic, CanRetryCreate: r.CanRetryCreate, DepositAvailable: r.DepositAvailable, DepositRequired: r.DepositRequired, Stage: w.Phase, ProviderStatus: r.Status, TaskId: w.TaskID,
		Commission: r.Commission, DocumentNumber: opt(w.Terms.DocumentNumber), DocumentName: opt(w.Terms.DocumentName), DocumentDate: opt(w.Terms.DocumentDate),
		PeriodFrom: opt(w.Terms.PeriodFrom), PeriodTo: opt(w.Terms.PeriodTo), SignatureForm: opt(r.SignatureForm), SentAt: r.Payout.SentAt,
		Steps: []apigen.PayoutStep{}, NextAction: r.NextAction, Token: r.Token, Note: r.Note}
	v.StageSince = w.Documents.StageSince
	v.CheckedAt = w.Documents.CheckedAt
	if w.TermsHash != "" && w.Phase != "legacy" {
		v.EmploymentKind = opt(w.Terms.EmploymentKind)
		v.ActRequired = &w.Terms.ActRequired
		v.RetainedTax = w.Documents.RetainedTax
		if !w.Terms.TaxRetention {
			zero := int64(0)
			v.RetainedTax = &zero
		}
	}
	amount := int64(r.Payout.Amount)
	if tax := v.RetainedTax; tax != nil && *tax >= 0 && *tax <= amount {
		net := amount - *tax
		v.ExecutorNet = &net
	}
	if fee := v.Commission; fee != nil && *fee >= 0 && amount <= math.MaxInt64-*fee {
		expense := amount + *fee
		v.PlatformExpense = &expense
	}
	if w.TermsHash != "" && !w.Terms.CommissionUnlimited {
		fee := int64(w.Terms.MaxCommission)
		v.MaxCommission = &fee
	}
	for _, step := range r.Steps {
		item := apigen.PayoutStep{Action: step.Action, State: step.State, UpdatedAt: step.UpdatedAt, Diagnostic: opt(step.Diagnostic)}
		if a := step.Approval; a != nil {
			item.AdminId = &a.AdminID
			item.ApprovedAt = &a.ApprovedAt
		}
		v.Steps = append(v.Steps, item)
	}
	return v, nil
}

func (h *Handlers) EnableManualPayoutBatch(ctx context.Context, req apigen.EnableManualPayoutBatchRequestObject) (apigen.EnableManualPayoutBatchResponseObject, error) {
	ctx, p, err := h.senior(ctx, "Admin.EnableManualPayoutBatch")
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, apperr.Validation("ids", "required")
	}
	if err = h.svc.EnableManualBatch(ctx, req.Body.Ids, p.UserID, req.Body.Reason); err != nil {
		return nil, adminError(err)
	}
	return apigen.EnableManualPayoutBatch204Response{}, nil
}

func (h *Handlers) ReconcileAdminPayout(ctx context.Context, req apigen.ReconcileAdminPayoutRequestObject) (apigen.ReconcileAdminPayoutResponseObject, error) {
	ctx, p, err := h.senior(ctx, "Admin.ReconcilePayout")
	if err != nil {
		return nil, err
	}
	if err = h.svc.ReconcileAdminPayout(ctx, req.Id, p.UserID); err != nil {
		return nil, toAPIError(err)
	}
	return apigen.ReconcileAdminPayout204Response{}, nil
}

func (h *Handlers) ApprovePayoutStep(ctx context.Context, req apigen.ApprovePayoutStepRequestObject) (apigen.ApprovePayoutStepResponseObject, error) {
	ctx, principal, err := h.senior(ctx, "Admin.ApprovePayoutStep")
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, apperr.Validation("action", "required")
	}
	b := req.Body
	if err = h.svc.ApproveStep(ctx, req.Id, principal.UserID, b.Action, b.Token, b.Reason); err != nil {
		return nil, adminError(err)
	}
	return apigen.ApprovePayoutStep204Response{}, nil
}

func (h *Handlers) EnableAutomaticPayout(ctx context.Context, req apigen.EnableAutomaticPayoutRequestObject) (apigen.EnableAutomaticPayoutResponseObject, error) {
	ctx, principal, err := h.senior(ctx, "Admin.EnableAutomaticPayout")
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, apperr.Validation("action", "required")
	}
	b := req.Body
	if err = h.svc.EnableAutomaticPayout(ctx, req.Id, principal.UserID, b.Action, b.Token, b.Reason); err != nil {
		return nil, adminError(err)
	}
	return apigen.EnableAutomaticPayout204Response{}, nil
}

func (h *Handlers) EnableManualPayout(ctx context.Context, req apigen.EnableManualPayoutRequestObject) (apigen.EnableManualPayoutResponseObject, error) {
	ctx, principal, err := h.senior(ctx, "Admin.EnableManualPayout")
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, apperr.Validation("reason", "required")
	}
	if err = h.svc.EnableManualPayout(ctx, req.Id, principal.UserID, req.Body.Reason); err != nil {
		return nil, adminError(err)
	}
	return apigen.EnableManualPayout204Response{}, nil
}

func (h *Handlers) RetryPayoutCreation(ctx context.Context, req apigen.RetryPayoutCreationRequestObject) (apigen.RetryPayoutCreationResponseObject, error) {
	ctx, principal, err := h.senior(ctx, "Admin.RetryPayoutCreation")
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b == nil {
		return nil, apperr.Validation("reason", "required")
	}
	next, err := h.svc.RetryRejectedCreate(ctx, req.Id, principal.UserID, b.Reason, money.Kopecks(b.Amount), money.Kopecks(b.MaxCommission))
	if err != nil {
		return nil, adminError(err)
	}
	return apigen.RetryPayoutCreation200JSONResponse{Id: next.ID}, nil
}
