package postgres

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type PayoutActDetails struct {
	BloggerOrgID                        uuid.UUID
	OrderNumber                         int64
	PublicationURL, PrivateChannelTitle string
	TopHours, DurationHours             int
	PublishedAt, RemovedAt              *time.Time
}

func (r *Placements) ForPayoutAct(ctx context.Context, id uuid.UUID) (PayoutActDetails, error) {
	row, err := r.s.q(ctx).GetPlacementForPayoutAct(ctx, id)
	if err != nil {
		return PayoutActDetails{}, r.s.fail(ctx, "Placement.ForPayoutAct", err)
	}
	var link, privateTitle string
	if !row.IsPublic && row.Title != nil {
		privateTitle = *row.Title
	}
	if row.Url != nil {
		link = *row.Url
	}
	return PayoutActDetails{BloggerOrgID: row.BloggerOrganizationID, OrderNumber: row.OrderNumber,
		PublicationURL: link, PrivateChannelTitle: privateTitle, TopHours: int(row.TopHours), DurationHours: int(row.DurationHours),
		PublishedAt: &row.PublishedAt, RemovedAt: serviceEnd(row.RemovedAt, row.RemoveAt)}, nil
}

// Документы отражают оплаченный период, даже если пост оставили в канале.
func serviceEnd(removed, scheduled *time.Time) *time.Time {
	if scheduled != nil && (removed == nil || scheduled.Before(*removed)) {
		return scheduled
	}
	return removed
}
