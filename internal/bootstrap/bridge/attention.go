package bridge

import (
	"context"

	admin "github.com/leha-creator/chanly/internal/admin/app"
	payout "github.com/leha-creator/chanly/internal/payout/app"
	"github.com/leha-creator/chanly/internal/payout/domain"
)

func PayoutAttention(s *payout.Service) admin.AttentionSource {
	return func(ctx context.Context, f admin.AttentionFilter) ([]admin.AttentionItem, int, error) {
		filter := domain.AdminFilter{AttentionAt: &f.At, Limit: f.Limit, Offset: f.Offset}
		if s.Config.ProviderScope != nil {
			filter.Scope = *s.Config.ProviderScope
		}
		page, err := s.Store.AdminRegistry(ctx, filter)
		if err != nil {
			return nil, 0, err
		}
		items := make([]admin.AttentionItem, 0, len(page.Entries))
		for _, row := range page.Entries {
			reason := "payout_delayed"
			switch row.Stage {
			case "failed", "create_failed":
				reason = "payout_failed"
			case "reconcile":
				reason = "payout_reconcile"
			}
			items = append(items, admin.AttentionItem{
				Kind: "payout", ID: row.ID, Reason: reason, Since: row.Since, DueAt: row.DueAt, Status: row.Stage,
			})
		}
		return items, page.Total, nil
	}
}
