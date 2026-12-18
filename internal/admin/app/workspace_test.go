package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

type attentionReader struct {
	WorkspaceReader
	read AttentionSource
}

func (r attentionReader) Attention(ctx context.Context, f AttentionFilter) ([]AttentionItem, int, error) {
	return r.read(ctx, f)
}

func fixtureAttention(rows []AttentionItem) AttentionSource {
	return func(_ context.Context, f AttentionFilter) ([]AttentionItem, int, error) {
		start := min(f.Offset, len(rows))
		end := min(start+f.Limit, len(rows))
		return rows[start:end], len(rows), nil
	}
}

func TestAttentionMergesPagesAndKeepsTiesStable(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	s := Service{Deps: Deps{
		Workspace: attentionReader{read: fixtureAttention([]AttentionItem{
			{Kind: "placement", ID: id, Since: at, DueAt: &at},
			{Kind: "ord", ID: id, Since: at, Subtype: "invoice"},
			{Kind: "ord", ID: id, Since: at, Subtype: "invoice_creatives"},
		})},
		PayoutAttention: fixtureAttention([]AttentionItem{
			{Kind: "payout", ID: id, Since: at, DueAt: &at},
			{Kind: "payout", ID: id, Since: at},
		}),
	}}
	for offset, expected := range []string{"payout", "placement", "ord:invoice", "ord:invoice_creatives", "payout"} {
		rows, total, err := s.Attention(t.Context(), AttentionFilter{Senior: true, At: at, Limit: 1, Offset: offset})
		if err != nil || len(rows) != 1 || total != 5 {
			t.Fatalf("offset %d: items=%+v total=%d error=%v", offset, rows, total, err)
		}
		got := rows[0].Kind
		if rows[0].Subtype != "" {
			got += ":" + rows[0].Subtype
		}
		if got != expected {
			t.Fatalf("offset %d: got %s want %s", offset, got, expected)
		}
	}
}

func TestAttentionSkipsFinancialSourceForModeratorAndPropagatesFailures(t *testing.T) {
	sourceError := errors.New("payout registry unavailable")
	s := Service{Deps: Deps{
		Workspace: attentionReader{read: fixtureAttention(nil)},
		PayoutAttention: func(context.Context, AttentionFilter) ([]AttentionItem, int, error) {
			return nil, 0, sourceError
		},
	}}
	for _, kind := range []string{"", "payout"} {
		if _, total, err := s.Attention(t.Context(), AttentionFilter{Kind: kind, Limit: 1}); err != nil || total != 0 {
			t.Fatalf("moderator kind=%q: total=%d error=%v", kind, total, err)
		}
	}
	if _, _, err := s.Attention(t.Context(), AttentionFilter{Senior: true, Limit: 1}); !errors.Is(err, sourceError) {
		t.Fatalf("source failure was lost: %v", err)
	}
}
