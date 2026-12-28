package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/payout/domain"
	"github.com/leha-creator/chanly/internal/platform/apperr"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

const (
	defaultPageLimit = 20
	maxPageLimit     = 100
)

// PayoutItem — строка blg/payouts: попытка, заказ и канал.
type PayoutItem struct {
	Period       *domain.PeriodBreakdown
	Registry     *domain.RegistryEntry
	ManualReview *bool
	Workflow     *WorkflowView
	domain.Payout
	Brief domain.PlacementBrief
}

func (s *Service) attachPeriods(ctx context.Context, items []PayoutItem) error {
	var ids []uuid.UUID
	for _, it := range items {
		if it.IsPeriod() {
			ids = append(ids, it.PlacementID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	store, ok := s.Store.(domain.PeriodStore)
	if !ok {
		return domain.ErrProviderDisabled
	}
	periods, err := store.PeriodBreakdowns(ctx, ids, uuid.Nil)
	if err != nil {
		return err
	}
	for i := range items {
		if !items[i].IsPeriod() {
			continue
		}
		b, ok := periods[items[i].PlacementID]
		if !ok {
			return domain.ErrInvalidPayout
		}
		items[i].Period = &b
	}
	return nil
}

// PayoutPage — страница выплат; NextCursor пуст на последней странице.
type PayoutPage struct {
	Items      []PayoutItem
	NextCursor string
	Total      int
}

type cursorJSON struct {
	At time.Time `json:"a"`
	ID uuid.UUID `json:"i"`
}

func encodeCursor(c domain.Cursor) string {
	raw, _ := json.Marshal(cursorJSON{At: c.At, ID: c.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (*domain.Cursor, error) {
	if s == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, apperr.Validation("cursor", "invalid")
	}
	var c cursorJSON
	if err := json.Unmarshal(raw, &c); err != nil || c.ID == uuid.Nil {
		return nil, apperr.Validation("cursor", "invalid")
	}
	return &domain.Cursor{At: c.At, ID: c.ID}, nil
}

// List — выплаты организации-блогера, новые сверху (listBloggerPayouts).
func (s *Service) List(ctx context.Context, orgID uuid.UUID, cursor string, limit int) (PayoutPage, error) {
	after, err := decodeCursor(cursor)
	if err != nil {
		return PayoutPage{}, err
	}
	if limit <= 0 {
		limit = defaultPageLimit
	}
	limit = min(limit, maxPageLimit)
	rows, err := s.Store.List(ctx, orgID, after, limit+1)
	if err != nil {
		return PayoutPage{}, err
	}
	var page PayoutPage
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		page.NextCursor = encodeCursor(domain.Cursor{At: last.CreatedAt, ID: last.ID})
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, p := range rows {
		ids = append(ids, p.PlacementID)
	}
	briefs, err := s.Placements.Brief(ctx, ids)
	if err != nil {
		return PayoutPage{}, fmt.Errorf("payout list briefs: %w", err)
	}
	for _, p := range rows {
		view, err := s.workflowView(ctx, p)
		if err != nil {
			return PayoutPage{}, err
		}
		page.Items = append(page.Items, PayoutItem{Payout: p, Brief: briefs[p.PlacementID], Workflow: view})
	}
	if err := s.attachPeriods(ctx, page.Items); err != nil {
		return PayoutPage{}, err
	}
	sum, err := s.Store.Summary(ctx, orgID)
	if err != nil {
		return PayoutPage{}, err
	}
	page.Total = sum.Count
	s.log.DebugContext(ctx, "payouts listed", logx.KeyOp, "Payout.List", logx.KeyOrganizationID, orgID, "count", len(page.Items))
	return page, nil
}

// Summary — итоги blg/payouts: получено и в работе (getBloggerPayoutSummary).
func (s *Service) Summary(ctx context.Context, orgID uuid.UUID) (domain.Summary, error) {
	periods, ok := s.Store.(domain.PeriodStore)
	if !ok {
		return s.Store.Summary(ctx, orgID)
	}
	var out domain.Summary
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		// Hold open periods through the totals read to avoid double counting at close.
		open, err := periods.PeriodBreakdowns(ctx, nil, orgID)
		if err != nil {
			return err
		}
		out, err = s.Store.Summary(ctx, orgID)
		if err != nil {
			return err
		}
		for _, period := range open {
			out.Accruing = append(out.Accruing, period)
			for _, item := range period.Items {
				if item.Amount <= 0 || item.Amount > math.MaxInt64-out.InProgress {
					return domain.ErrInvalidPayout
				}
				out.InProgress += item.Amount
			}
		}
		sort.Slice(out.Accruing, func(i, j int) bool { return out.Accruing[i].Start.After(out.Accruing[j].Start) })
		return nil
	})
	return out, err
}
