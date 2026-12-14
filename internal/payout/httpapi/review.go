package httpapi

import (
	"context"

	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/apperr"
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
		// Admin cards expose downloads only, never executor signing links.
		view.Documents.AgreementSigningURL = ""
		view.Documents.AcceptanceSigningURL = ""
		view.Documents.ManualFormURL = ""
	}
	out, err := h.adminPayouts(ctx, items)
	if err != nil {
		return nil, err
	}
	w := r.Workflow
	v := apigen.GetPayoutReview200JSONResponse{Payout: out[0], Manual: r.Manual, Stage: w.Phase, ProviderStatus: r.Status, TaskId: w.TaskID,
		Commission: r.Commission, DocumentNumber: opt(w.Terms.DocumentNumber), DocumentName: opt(w.Terms.DocumentName), DocumentDate: opt(w.Terms.DocumentDate),
		PeriodFrom: opt(w.Terms.PeriodFrom), PeriodTo: opt(w.Terms.PeriodTo), SignatureForm: opt(r.SignatureForm), SentAt: r.Payout.SentAt,
		Steps: []apigen.PayoutStep{}, NextAction: r.NextAction, Token: r.Token, Note: r.Note}
	if w.TermsHash != "" && !w.Terms.CommissionUnlimited {
		fee := int64(w.Terms.MaxCommission)
		v.MaxCommission = &fee
	}
	for _, step := range r.Steps {
		item := apigen.PayoutStep{Action: step.Action, State: step.State, UpdatedAt: step.UpdatedAt}
		if a := step.Approval; a != nil {
			item.AdminId = &a.AdminID
			item.ApprovedAt = &a.ApprovedAt
		}
		v.Steps = append(v.Steps, item)
	}
	return v, nil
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
