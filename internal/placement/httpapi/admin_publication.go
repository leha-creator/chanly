package httpapi

import (
	"context"

	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/httpx"
)

func (h *Handlers) CheckAdminPlacementPublication(ctx context.Context, req apigen.CheckAdminPlacementPublicationRequestObject) (apigen.CheckAdminPlacementPublicationResponseObject, error) {
	ctx, _, err := httpx.AdminContext(ctx, h.log, "Placement.CheckAdminPublication", httpx.AdminAny...)
	if err != nil {
		return nil, err
	}
	result, err := h.svc.CheckAdminPublication(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return apigen.CheckAdminPlacementPublication200JSONResponse{
		CheckedAt: result.CheckedAt, Result: apigen.AdminPublicationCheckResult(result.Result),
		Reason: apigen.AdminPublicationCheckReason(result.Reason),
	}, nil
}
