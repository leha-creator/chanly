package httpapi

import (
	"context"

	"github.com/leha-creator/chanly/internal/apigen"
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
