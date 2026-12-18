package app

import (
	"cmp"
	"context"
	"time"

	"github.com/google/uuid"
)

type AttentionItem struct {
	Kind    string
	ID      uuid.UUID `json:"id"`
	Subtype string
	Reason  string `json:"reason_code"`
	Since   time.Time
	DueAt   *time.Time `json:"due_at"`
	Status  string
}

type AttentionFilter struct {
	Kind          string
	Senior        bool
	At            time.Time
	Offset, Limit int
}

type OrganizationSide struct {
	Orders, Placements, Disputes int
}

type OrganizationSummary struct {
	Channels, Invoices, Payouts int
	Advertiser, Blogger         OrganizationSide
}

type WorkspaceReader interface {
	Attention(context.Context, AttentionFilter) ([]AttentionItem, int, error)
	OrganizationSummary(context.Context, uuid.UUID, bool) (OrganizationSummary, error)
}

type AttentionSource func(context.Context, AttentionFilter) ([]AttentionItem, int, error)

func compareAttention(a, b AttentionItem) int {
	if a.DueAt == nil && b.DueAt != nil {
		return 1
	}
	if a.DueAt != nil && b.DueAt == nil {
		return -1
	}
	if a.DueAt != nil {
		if order := a.DueAt.Compare(*b.DueAt); order != 0 {
			return order
		}
	}
	return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.ID.String(), b.ID.String()), cmp.Compare(a.Subtype, b.Subtype))
}

type attentionStream struct {
	source        AttentionSource
	items         []AttentionItem
	total, loaded int
}

func (s *attentionStream) load(ctx context.Context, f AttentionFilter) error {
	f.Offset = s.loaded
	items, total, err := s.source(ctx, f)
	if err != nil {
		return err
	}
	s.items, s.total = items, total
	s.loaded += len(items)
	if len(items) == 0 {
		s.loaded = total
	}
	return nil
}

func (s *Service) Attention(ctx context.Context, f AttentionFilter) ([]AttentionItem, int, error) {
	if f.Kind == "payout" {
		if !f.Senior {
			return nil, 0, nil
		}
		return s.PayoutAttention(ctx, f)
	}
	if f.Kind != "" || !f.Senior {
		return s.Workspace.Attention(ctx, f)
	}
	left, right := attentionStream{source: s.Workspace.Attention}, attentionStream{source: s.PayoutAttention}
	if err := left.load(ctx, f); err != nil {
		return nil, 0, err
	}
	if err := right.load(ctx, f); err != nil {
		return nil, 0, err
	}
	total := left.total + right.total
	out := make([]AttentionItem, 0, f.Limit)
	if f.Offset >= total {
		return out, total, nil
	}
	for seen := 0; len(out) < f.Limit; seen++ {
		for _, stream := range []*attentionStream{&left, &right} {
			if len(stream.items) == 0 && stream.loaded < stream.total {
				if err := stream.load(ctx, f); err != nil {
					return nil, 0, err
				}
			}
		}
		if len(left.items) == 0 && len(right.items) == 0 {
			break
		}
		next := &left
		if len(left.items) == 0 || (len(right.items) > 0 && compareAttention(right.items[0], left.items[0]) < 0) {
			next = &right
		}
		if seen >= f.Offset {
			out = append(out, next.items[0])
		}
		next.items = next.items[1:]
	}
	return out, total, nil
}
