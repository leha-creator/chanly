package httpapi

import (
	"context"
	"github.com/leha-creator/chanly/internal/payout/app"
	"github.com/leha-creator/chanly/internal/platform/money"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
)

func scheduleScope(org, placement *apigen.Uuid) (domain.ScheduleScope, error) {
	var scope domain.ScheduleScope
	if org != nil && placement != nil || org != nil && *org == uuid.Nil || placement != nil && *placement == uuid.Nil {
		return scope, apperr.Validation("scope", "invalid")
	}
	if org != nil {
		scope.OrganizationID = *org
	}
	if placement != nil {
		scope.PlacementID = *placement
	}
	return scope, nil
}

func (h *Handlers) GetPayoutSchedule(ctx context.Context, req apigen.GetPayoutScheduleRequestObject) (apigen.GetPayoutScheduleResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.GetPayoutSchedule")
	if err != nil {
		return nil, err
	}
	scope, err := scheduleScope(req.Params.OrganizationId, req.Params.PlacementId)
	if err != nil {
		return nil, err
	}
	a, err := h.svc.PayoutSchedule(ctx, scope)
	if err != nil {
		return nil, adminError(err)
	}
	out := apigen.GetPayoutSchedule200JSONResponse{Calendar: opt(a.Calendar), TransitionAt: a.Transition, OrganizationName: opt(a.OrganizationName), Overrides: opt(a.Overrides), Mode: apigen.PayoutScheduleMode(a.Mode), Revision: a.Revision,
		Monthly: a.Monthly, InheritedMonthly: a.InheritedMonthly, Available: a.Available, Locked: a.Locked,
		PeriodId: opt(a.PeriodID), Amount: opt(apigen.Money(a.Amount))}
	if scope.OrganizationID != uuid.Nil && !a.Locked {
		summary, err := h.svc.Summary(ctx, scope.OrganizationID)
		if err != nil {
			return nil, adminError(err)
		}
		open := make([]apigen.PayoutPeriod, 0, len(summary.Accruing))
		for _, period := range summary.Accruing {
			open = append(open, *periodOf(&period))
		}
		out.OpenPeriods = &open
		if a.Bank {
			b, err := h.svc.BankDetails(ctx, scope.OrganizationID)
			if err != nil {
				return nil, adminError(err)
			}
			out.BankDetails = &apigen.PayoutBankDetails{Name: b.Name, Inn: b.INN, Kpp: b.KPP, Account: b.Account, Bank: b.Bank, Bik: b.BIK, Correspondent: b.Correspondent, Vat: b.VAT}
		}
		if a.Monthly && a.Available {
			preview, token, err := h.svc.MergePreview(ctx, scope.OrganizationID)
			if err != nil {
				return nil, adminError(err)
			}
			out.MergePreview = periodOf(preview)
			out.MergeToken = opt(token)
		}
	}
	return out, nil
}

func (h *Handlers) SetPayoutSchedule(ctx context.Context, req apigen.SetPayoutScheduleRequestObject) (apigen.SetPayoutScheduleResponseObject, error) {
	ctx, p, err := h.senior(ctx, "Admin.SetPayoutSchedule")
	if err != nil {
		return nil, err
	}
	scope, err := scheduleScope(req.Params.OrganizationId, req.Params.PlacementId)
	if err != nil {
		return nil, err
	}
	b := req.Body
	if b == nil || !scope.Allows(string(b.Mode)) {
		return nil, apperr.Validation("mode", "invalid")
	}
	if b.MergeToken != nil {
		if scope.OrganizationID == uuid.Nil || b.PeriodId != nil || string(b.Mode) != domain.ScheduleMonthly {
			return nil, apperr.Validation("merge_token", "invalid")
		}
		if err := h.svc.MergePending(ctx, p.UserID, scope.OrganizationID, b.Revision, *b.MergeToken, b.Reason); err != nil {
			return nil, adminError(err)
		}
		return apigen.SetPayoutSchedule204Response{}, nil
	}
	var period uuid.UUID
	if b.PeriodId != nil {
		period = *b.PeriodId
		if period == uuid.Nil || scope.PlacementID == uuid.Nil {
			return nil, apperr.Validation("period_id", "invalid")
		}
	}
	calendar := ""
	if b.Calendar != nil {
		calendar = *b.Calendar
	}
	if err = h.svc.SetSchedule(ctx, p.UserID, scope, string(b.Mode), b.Revision, period, b.Reason, calendar); err != nil {
		return nil, adminError(err)
	}
	return apigen.SetPayoutSchedule204Response{}, nil
}

func (h *Handlers) ListPayoutPeriods(ctx context.Context, req apigen.ListPayoutPeriodsRequestObject) (apigen.ListPayoutPeriodsResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.ListPayoutPeriods")
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	if req.Params.PeriodId != nil {
		id = *req.Params.PeriodId
		if id == uuid.Nil {
			return nil, apperr.Validation("period_id", "invalid")
		}
	}
	rows, err := h.svc.OpenPeriods(ctx, id)
	if err != nil {
		return nil, adminError(err)
	}
	out := make(apigen.ListPayoutPeriods200JSONResponse, 0, len(rows))
	for _, row := range rows {
		p := periodOf(&row.PeriodBreakdown)
		p.OrganizationId = opt(row.OrganizationID)
		p.OrganizationName = opt(row.OrganizationName)
		p.Amount = opt(apigen.Money(row.Amount))
		p.LegalType = opt(row.LegalType)
		p.ReadyAt = opt(row.ReadyAt)
		p.Token = opt(row.Token)
		p.Blocked = opt(row.Blocked)
		out = append(out, *p)
	}
	return out, nil
}

func (h *Handlers) ClosePayoutPeriod(ctx context.Context, req apigen.ClosePayoutPeriodRequestObject) (apigen.ClosePayoutPeriodResponseObject, error) {
	ctx, principal, err := h.senior(ctx, "Admin.ClosePayoutPeriod")
	if err != nil {
		return nil, err
	}
	body := req.Body
	if body == nil {
		return nil, apperr.Validation("period_id", "invalid")
	}
	err = h.svc.CloseEarly(ctx, app.EarlyDecision{ID: body.PeriodId, Admin: principal.UserID, Amount: money.Kopecks(body.Amount), Token: body.Token, Reason: body.Reason})
	if err != nil {
		return nil, adminError(err)
	}
	return apigen.ClosePayoutPeriod200JSONResponse{PayoutId: body.PeriodId}, nil
}
