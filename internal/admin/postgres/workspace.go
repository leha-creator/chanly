package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/admin/app"
	"github.com/leha-creator/chanly/internal/admin/postgres/sqlc"
)

type Workspace struct {
	*Store
	ScheduledGrace time.Duration
	SupportBot     string
	ORDEnabled     bool
}

func (w Workspace) Attention(ctx context.Context, f app.AttentionFilter) ([]app.AttentionItem, int, error) {
	result, err := w.q(ctx).WorkspaceAttention(ctx, sqlc.WorkspaceAttentionParams{
		Kind: f.Kind, Senior: f.Senior, CalculatedAt: f.At, SupportBot: w.SupportBot,
		OrdEnabled: w.ORDEnabled, ScheduledGraceSeconds: int64(w.ScheduledGrace / time.Second),
		Lim: int32(f.Limit), Off: int64(f.Offset),
	})
	if err != nil {
		return nil, 0, w.fail(ctx, "Admin.Attention", err)
	}
	var items []app.AttentionItem
	if err := json.Unmarshal(result.Items, &items); err != nil {
		return nil, 0, w.fail(ctx, "Admin.Attention.Decode", err)
	}
	return items, int(result.Total), nil
}

func (w Workspace) OrganizationSummary(ctx context.Context, id uuid.UUID, senior bool) (app.OrganizationSummary, error) {
	r, err := w.q(ctx).WorkspaceOrganizationSummary(ctx, sqlc.WorkspaceOrganizationSummaryParams{OrganizationID: id, Senior: senior})
	if err != nil {
		return app.OrganizationSummary{}, w.fail(ctx, "Admin.OrganizationSummary", err)
	}
	return app.OrganizationSummary{
		Channels: int(r.Channels), Invoices: int(r.Invoices), Payouts: int(r.Payouts),
		Advertiser: app.OrganizationSide{Orders: int(r.AdvertiserOrders), Placements: int(r.AdvertiserPlacements), Disputes: int(r.AdvertiserDisputes)},
		Blogger:    app.OrganizationSide{Orders: int(r.BloggerOrders), Placements: int(r.BloggerPlacements), Disputes: int(r.BloggerDisputes)},
	}, nil
}
