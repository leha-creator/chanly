package httpapi

import (
	"context"

	"github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/adminpage"
	"github.com/leha-creator/chanly/internal/platform/httpx"
)

func (h *Handlers) ListAdminUsers(ctx context.Context, req apigen.ListAdminUsersRequestObject) (apigen.ListAdminUsersResponseObject, error) {
	ctx, p, err := httpx.AdminContext(ctx, h.log, "Account.ListAdminUsers", httpx.AdminAny...)
	if err != nil {
		return nil, err
	}
	pg, err := adminpage.Parse(req.Params.Cursor, req.Params.Limit)
	if err != nil {
		return nil, err
	}
	filter := domain.AdminUserFilter{Offset: pg.Offset, Limit: pg.Limit}
	if req.Params.Query != nil {
		filter.Query = *req.Params.Query
	}
	if req.Params.Status != nil {
		filter.Status = string(*req.Params.Status)
	}
	items, total, err := h.svc.ListAdminUsers(ctx, filter)
	if err != nil {
		return nil, err
	}
	out := apigen.ListAdminUsers200JSONResponse{Items: make([]apigen.AdminUserListItem, 0, len(items)), Total: &total, NextCursor: pg.Next(total)}
	for _, item := range items {
		user := toAdminUser(p, item.User)
		out.Items = append(out.Items, apigen.AdminUserListItem{
			Id: user.Id, Email: user.Email, Status: apigen.AdminUserListItemStatus(user.Status),
			AdminRole: user.AdminRole, CreatedAt: user.CreatedAt, LastLoginAt: user.LastLoginAt,
			BlockedAt: user.BlockedAt, BlockedReason: user.BlockedReason, OrganizationCount: item.OrganizationCount,
		})
	}
	return out, nil
}

func (h *Handlers) GetAdminUser(ctx context.Context, req apigen.GetAdminUserRequestObject) (apigen.GetAdminUserResponseObject, error) {
	ctx, p, err := httpx.AdminContext(ctx, h.log, "Account.GetAdminUser", httpx.AdminAny...)
	if err != nil {
		return nil, err
	}
	user, organizations, err := h.svc.AdminUserDetail(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := apigen.GetAdminUser200JSONResponse{
		User: toAdminUser(p, *user), Organizations: make([]apigen.AdminOrganizationListItem, 0, len(organizations)),
	}
	for _, organization := range organizations {
		out.Organizations = append(out.Organizations, toAdminOrganizationItem(p, organization))
	}
	if h.LinkedSupportConversation != nil {
		out.SupportConversationId, err = h.LinkedSupportConversation(ctx, req.Id)
		if err != nil {
			h.log.WarnContext(ctx, "admin support link unavailable", "user_id", req.Id)
		}
	}
	return out, nil
}
