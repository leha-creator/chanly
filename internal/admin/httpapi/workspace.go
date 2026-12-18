package httpapi

import (
	"context"
	"errors"

	"github.com/leha-creator/chanly/internal/admin/app"
	"github.com/leha-creator/chanly/internal/admin/domain"
	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/adminpage"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/httpx"
)

func (h *Handlers) ListAdminAttention(ctx context.Context, req apigen.ListAdminAttentionRequestObject) (apigen.ListAdminAttentionResponseObject, error) {
	ctx, p, err := httpx.AdminContext(ctx, h.log, "Admin.Attention", httpx.AdminAny...)
	if err != nil {
		return nil, err
	}
	pg, err := adminpage.Parse(req.Params.Cursor, req.Params.Limit)
	if err != nil {
		return nil, err
	}
	f := app.AttentionFilter{At: h.svc.Clock.Now().UTC(), Senior: httpx.IsSenior(p), Offset: pg.Offset, Limit: pg.Limit}
	if req.Params.Kind != nil {
		f.Kind = string(*req.Params.Kind)
	}
	items, total, err := h.svc.Attention(ctx, f)
	if err != nil {
		return nil, err
	}
	out := apigen.ListAdminAttention200JSONResponse{CalculatedAt: f.At, Total: &total, Items: make([]apigen.AdminAttentionItem, 0, len(items))}
	if pg.Offset < total {
		out.NextCursor = pg.Next(total)
	}
	for _, row := range items {
		item := apigen.AdminAttentionItem{Kind: apigen.AdminAttentionKind(row.Kind), ObjectId: row.ID,
			ReasonCode: apigen.AdminAttentionItemReasonCode(row.Reason), Since: row.Since, DueAt: row.DueAt,
			Status: row.Status, AvailableActions: []string{"view"},
		}
		if row.Subtype != "" {
			item.Subtype = &row.Subtype
		}
		out.Items = append(out.Items, item)
	}
	h.log.DebugContext(ctx, "admin attention listed", "count", len(items), "total", total, "kind", f.Kind)
	return out, nil
}

func (h *Handlers) GetAdminOrganizationSummary(ctx context.Context, req apigen.GetAdminOrganizationSummaryRequestObject) (apigen.GetAdminOrganizationSummaryResponseObject, error) {
	ctx, p, err := httpx.AdminContext(ctx, h.log, "Admin.OrganizationSummary", httpx.AdminAny...)
	if err != nil {
		return nil, err
	}
	senior := httpx.IsSenior(p)
	r, err := h.svc.Workspace.OrganizationSummary(ctx, req.Id, senior)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, apperr.NotFound("organization not found")
	}
	if err != nil {
		return nil, err
	}
	out := apigen.GetAdminOrganizationSummary200JSONResponse{
		Channels:   r.Channels,
		Advertiser: organizationSide(r.Advertiser),
		Blogger:    organizationSide(r.Blogger),
	}
	if senior {
		out.Invoices, out.Payouts = &r.Invoices, &r.Payouts
	}
	return out, nil
}

func organizationSide(row app.OrganizationSide) apigen.AdminOrganizationSideSummary {
	return apigen.AdminOrganizationSideSummary{Orders: row.Orders, Placements: row.Placements, Disputes: row.Disputes}
}
