package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/leha-creator/chanly/internal/apigen"
)

type payoutActPDF struct {
	id   uuid.UUID
	body []byte
}

func (r payoutActPDF) write(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="act-`+r.id.String()+`.pdf"`)
	w.Header().Set("Cache-Control", "private, no-store")
	_, err := w.Write(r.body)
	return err
}

func (r payoutActPDF) VisitGetBloggerPayoutActPdfResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r payoutActPDF) VisitGetAdminPayoutActPdfResponse(w http.ResponseWriter) error {
	return r.write(w)
}

func (h *Handlers) GetBloggerPayoutActPdf(ctx context.Context, req apigen.GetBloggerPayoutActPdfRequestObject) (apigen.GetBloggerPayoutActPdfResponseObject, error) {
	org, _, err := blogger(ctx)
	if err != nil {
		return nil, err
	}
	body, err := h.svc.BloggerAct(ctx, org, req.Id)
	if err != nil {
		return nil, toAPIError(err)
	}
	return payoutActPDF{req.Id, body}, nil
}

func (h *Handlers) GetAdminPayoutActPdf(ctx context.Context, req apigen.GetAdminPayoutActPdfRequestObject) (apigen.GetAdminPayoutActPdfResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.GetPayoutAct")
	if err != nil {
		return nil, err
	}
	body, err := h.svc.AdminAct(ctx, req.Id)
	if err != nil {
		return nil, toAPIError(err)
	}
	return payoutActPDF{req.Id, body}, nil
}
