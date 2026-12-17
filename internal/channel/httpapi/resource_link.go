package httpapi

import (
	"context"

	"github.com/leha-creator/chanly/internal/apigen"
)

func (h *Handlers) SetAdminChannelResourceLink(ctx context.Context, req apigen.SetAdminChannelResourceLinkRequestObject) (apigen.SetAdminChannelResourceLinkResponseObject, error) {
	if _, err := h.admin(ctx, "Admin.SetChannelResourceLink"); err != nil {
		return nil, err
	}
	if err := h.svc.SetAdminResourceLink(ctx, req.Id, req.Body.Link); err != nil {
		return nil, err
	}
	return apigen.SetAdminChannelResourceLink204Response{}, nil
}

func (h *Handlers) SetBloggerChannelResourceLink(ctx context.Context, req apigen.SetBloggerChannelResourceLinkRequestObject) (apigen.SetBloggerChannelResourceLinkResponseObject, error) {
	org, err := blogger(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.SetBloggerResourceLink(ctx, org, req.Id, req.Body.Link); err != nil {
		return nil, err
	}
	return apigen.SetBloggerChannelResourceLink204Response{}, nil
}
