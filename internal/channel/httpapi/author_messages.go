package httpapi

import (
	"context"

	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/httpx"
)

func (h *Handlers) GetAdminChannelContactMethods(ctx context.Context, req apigen.GetAdminChannelContactMethodsRequestObject) (apigen.GetAdminChannelContactMethodsResponseObject, error) {
	if _, err := h.admin(ctx, "Admin.ChannelContactMethods"); err != nil {
		return nil, err
	}
	methods, err := h.svc.AuthorContactMethods(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.ChannelContactMethodItem, 0, len(methods))
	for _, method := range methods {
		items = append(items, apigen.ChannelContactMethodItem{Method: apigen.ChannelContactMethod(method)})
	}
	return apigen.GetAdminChannelContactMethods200JSONResponse{Items: items}, nil
}

func (h *Handlers) ListAdminChannelMessages(ctx context.Context, req apigen.ListAdminChannelMessagesRequestObject) (apigen.ListAdminChannelMessagesResponseObject, error) {
	p, err := httpx.RequireAdmin(ctx, h.log, "Admin.ListChannelMessages", httpx.AdminAny...)
	if err != nil {
		return nil, err
	}
	limit, cursor := 20, ""
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	if req.Params.Cursor != nil {
		cursor = *req.Params.Cursor
	}
	rows, next, err := h.svc.AuthorMessageHistory(ctx, req.Id, cursor, limit)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.ChannelAuthorMessageHistoryItem, 0, len(rows))
	for _, row := range rows {
		label := "Администратор"
		if row.ActorEmail != "" {
			label = httpx.EmailFor(p, row.ActorEmail)
		}
		items = append(items, apigen.ChannelAuthorMessageHistoryItem{Id: row.ID, CreatedAt: row.CreatedAt, ActorLabel: label, Method: apigen.ChannelContactMethod(row.Method), Text: row.Body, Status: apigen.ChannelAuthorMessageStatus(row.Status)})
	}
	return apigen.ListAdminChannelMessages200JSONResponse{Items: items, NextCursor: opt(next)}, nil
}

func (h *Handlers) SendAdminChannelMessage(ctx context.Context, req apigen.SendAdminChannelMessageRequestObject) (apigen.SendAdminChannelMessageResponseObject, error) {
	admin, err := h.admin(ctx, "Admin.SendChannelMessage")
	if err != nil {
		return nil, err
	}
	if err = h.svc.QueueAuthorMessage(ctx, req.Id, admin, req.Params.IdempotencyKey, string(req.Body.Method), req.Body.Text); err != nil {
		return nil, err
	}
	return apigen.SendAdminChannelMessage202JSONResponse{Status: "queued"}, nil
}
