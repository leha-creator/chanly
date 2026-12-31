package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/billing/domain"
)

func toClosingAct(a domain.ClosingAct, prefix string) apigen.ClosingAct {
	base := prefix + "/closing-acts/" + a.ID.String() + "/"
	item := apigen.ClosingAct{
		Id: a.ID, Number: a.Number, Period: a.Period.String(), PlacementsAmount: apigen.Money(a.PlacementsAmount),
		FeeAmount: apigen.Money(a.FeeAmount), CreatedAt: a.CreatedAt,
		ReportUrl: base + string(domain.DocumentReport),
	}
	if a.ActKey != "" {
		url := base + string(domain.DocumentAct)
		item.ActUrl = &url
	}
	return item
}

// ListClosingActs — отчёты агента и акты организации по месяцам (R-16, R-19).
func (h *Handlers) ListClosingActs(ctx context.Context, req apigen.ListClosingActsRequestObject) (apigen.ListClosingActsResponseObject, error) {
	org, _, err := advertiser(ctx)
	if err != nil {
		return nil, err
	}
	page, err := h.closingPage(ctx, org, deref(req.Params.Cursor), deref(req.Params.Limit), "/api/v1")
	if err != nil {
		return nil, err
	}
	return page, nil
}

func (h *Handlers) ListAdminClosingActs(ctx context.Context, req apigen.ListAdminClosingActsRequestObject) (apigen.ListAdminClosingActsResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.ListClosingActs")
	if err != nil {
		return nil, err
	}
	page, err := h.closingPage(ctx, req.Id, deref(req.Params.Cursor), deref(req.Params.Limit), "/api/v1/admin/organizations/"+req.Id.String())
	if err != nil {
		return nil, err
	}
	return apigen.ListAdminClosingActs200JSONResponse(page), nil
}

func (h *Handlers) closingPage(ctx context.Context, org uuid.UUID, cursor string, limit int, prefix string) (apigen.ListClosingActs200JSONResponse, error) {
	page, err := h.svc.ListClosingActs(ctx, org, cursor, limit)
	if err != nil {
		return apigen.ListClosingActs200JSONResponse{}, err
	}
	items := make([]apigen.ClosingAct, 0, len(page.Items))
	for _, a := range page.Items {
		items = append(items, toClosingAct(a, prefix))
	}
	return apigen.ListClosingActs200JSONResponse{Items: items, NextCursor: opt(page.NextCursor)}, nil
}

// closingPDF — отчёт агента или акт с периодом и видом документа в имени файла.
type closingPDF struct{ pdfFile }

func (r closingPDF) VisitGetClosingActPdfResponse(w http.ResponseWriter) error { return r.write(w) }
func (r closingPDF) VisitGetAdminClosingActPdfResponse(w http.ResponseWriter) error {
	return r.write(w)
}

func (h *Handlers) GetAdminClosingActPdf(ctx context.Context, req apigen.GetAdminClosingActPdfRequestObject) (apigen.GetAdminClosingActPdfResponseObject, error) {
	ctx, _, err := h.senior(ctx, "Admin.GetClosingActPdf")
	if err != nil {
		return nil, err
	}
	return h.closingFile(ctx, req.Id, req.ClosingId, domain.ClosingDocument(req.Document))
}

func (h *Handlers) GetClosingActPdf(ctx context.Context, req apigen.GetClosingActPdfRequestObject) (apigen.GetClosingActPdfResponseObject, error) {
	org, _, err := advertiser(ctx)
	if err != nil {
		return nil, err
	}
	return h.closingFile(ctx, org, req.Id, domain.ClosingDocument(req.Document))
}

func (h *Handlers) closingFile(ctx context.Context, org, id uuid.UUID, document domain.ClosingDocument) (*closingPDF, error) {
	act, body, size, err := h.svc.ClosingActPDF(ctx, org, id, document)
	if err != nil {
		return nil, err
	}
	// Имя файла латиницей: номер документа начинается с кириллической «А».
	return &closingPDF{pdfFile{name: "closing-" + act.Period.String() + "-" + string(document), body: body, size: size}}, nil
}
