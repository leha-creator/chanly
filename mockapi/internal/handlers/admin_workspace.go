package handlers

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/store"
)

func placementOrganization(tx *store.Tx, p *store.Placement, id *uuid.UUID, side string) bool {
	if id == nil {
		return true
	}
	o, _ := tx.Order(p.OrderID)
	return (side != "blogger" && o != nil && o.OrgID == *id) ||
		(side != "advertiser" && p.BloggerOrgID == *id)
}

func orderOrganization(tx *store.Tx, o *store.Order, id *uuid.UUID, side string) bool {
	if id == nil || (side != "blogger" && o.OrgID == *id) {
		return true
	}
	return side != "advertiser" && slices.ContainsFunc(tx.OrderPlacements(o.ID), func(p *store.Placement) bool {
		return p.BloggerOrgID == *id
	})
}

func (h *Handlers) GetAdminOrganizationSummary(ctx context.Context, req api.GetAdminOrganizationSummaryRequestObject) (api.GetAdminOrganizationSummaryResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	viewer, err := admin(ctx, tx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Org(req.Id); err != nil {
		return nil, err
	}
	out := api.GetAdminOrganizationSummary200JSONResponse{}
	for _, c := range tx.D.Channels {
		if c.Status != "unclaimed" && c.OrgID != nil && *c.OrgID == req.Id {
			out.Channels++
		}
	}
	for side, summary := range map[string]*api.AdminOrganizationSideSummary{"advertiser": &out.Advertiser, "blogger": &out.Blogger} {
		for _, o := range tx.D.Orders {
			if orderOrganization(tx, o, &req.Id, side) {
				summary.Orders++
			}
		}
		for _, p := range tx.D.Placements {
			if !placementOrganization(tx, p, &req.Id, side) {
				continue
			}
			summary.Placements++
			if p.Dispute != nil {
				summary.Disputes++
			}
		}
	}
	if isSenior(viewer) {
		invoices, payouts := 0, 0
		for _, i := range tx.D.Invoices {
			if i.OrgID == req.Id {
				invoices++
			}
		}
		for _, p := range tx.D.Payouts {
			if p.OrgID == req.Id && tx.LastPayout(p.PlacementID) == p {
				payouts++
			}
		}
		out.Invoices, out.Payouts = &invoices, &payouts
	}
	return out, nil
}

func (h *Handlers) GetAdminBankTransaction(ctx context.Context, req api.GetAdminBankTransactionRequestObject) (api.GetAdminBankTransactionResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	if _, err := senior(ctx, tx); err != nil {
		return nil, err
	}
	row, err := findBankTx(tx, req.Id)
	if err != nil {
		return nil, err
	}
	return api.GetAdminBankTransaction200JSONResponse(bankTx(tx, row)), nil
}

func mockPayoutStage(p *store.Payout) string {
	switch {
	case p.Status == "failed":
		return "failed"
	case p.Status == "succeeded":
		return "paid"
	case p.Method == "bank_transfer":
		return "bank"
	case p.Status == "sent":
		return "running"
	default:
		return "preparing"
	}
}

func (h *Handlers) ListAdminAttention(ctx context.Context, req api.ListAdminAttentionRequestObject) (api.ListAdminAttentionResponseObject, error) {
	tx, done := h.st.Begin(ctx)
	defer done()
	viewer, err := admin(ctx, tx)
	if err != nil {
		return nil, err
	}
	rows := []api.AdminAttentionItem{}
	add := func(kind api.AdminAttentionKind, id uuid.UUID, reason api.AdminAttentionItemReasonCode, status string, since time.Time, due *time.Time, subtype *string) {
		if req.Params.Kind == nil || *req.Params.Kind == kind {
			rows = append(rows, api.AdminAttentionItem{Kind: kind, ObjectId: id, ReasonCode: reason,
				Status: status, Since: since, DueAt: due, Subtype: subtype, AvailableActions: []string{"view"}})
		}
	}
	for _, p := range tx.D.Placements {
		if p.Status == "scheduled" && p.PublishAt != nil && p.PublishedAt == nil && !tx.Now.Before(p.PublishAt.Add(5*time.Minute)) {
			due := p.PublishAt.Add(5 * time.Minute)
			add("placement", p.ID, "publication_overdue", p.Status, *p.PublishAt, &due, nil)
		} else if removalOverdue(tx, p) && p.RemoveAt != nil {
			add("placement", p.ID, "removal_overdue", p.Status, *p.RemoveAt, p.RemoveAt, nil)
		}
	}
	if isSenior(viewer) {
		for _, p := range tx.D.Payouts {
			if tx.LastPayout(p.PlacementID) != p {
				continue
			}
			switch p.Status {
			case "failed":
				since := p.CreatedAt
				if p.CompletedAt != nil {
					since = *p.CompletedAt
				}
				add("payout", p.ID, "payout_failed", mockPayoutStage(p), since, nil, nil)
			case "sent", "created":
				wait := 30 * time.Minute
				if p.Method == "bank_transfer" {
					wait = 24 * time.Hour
				}
				due := p.CreatedAt.Add(wait)
				if !tx.Now.Before(due) {
					add("payout", p.ID, "payout_delayed", mockPayoutStage(p), p.CreatedAt, &due, nil)
				}
			}
		}
		for _, b := range tx.D.BankTxs {
			if b.MatchStatus == "unmatched" {
				add("bank_transaction", b.ID, "bank_unmatched", b.MatchStatus, b.CreatedAt, nil, nil)
			}
		}
	}
	for _, o := range tx.D.OrdObjects {
		if o.Status == "error" {
			add("ord", o.ID, "ord_error", o.Status, o.UpdatedAt, nil, &o.Type)
		}
	}
	if support := tx.D.Support; support != nil {
		for id, c := range support.Conversations {
			if c.Status != "open" || c.LastIncoming <= c.AnsweredThrough {
				continue
			}
			for _, m := range support.Messages[id] {
				if m.Direction != "inbound" || m.Sequence <= c.AnsweredThrough || m.Deleted {
					continue
				}
				due := m.CreatedAt.Add(time.Hour)
				if !tx.Now.Before(due) {
					add("support", id, "support_overdue", string(c.Status), m.CreatedAt, &due, nil)
				}
				break
			}
		}
	}
	slices.SortFunc(rows, func(a, b api.AdminAttentionItem) int {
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
			cmp.Compare(a.ObjectId.String(), b.ObjectId.String()), cmp.Compare(valueOrEmpty(a.Subtype), valueOrEmpty(b.Subtype)))
	})
	items, cursor, total := page(rows, req.Params.Limit, req.Params.Cursor)
	return api.ListAdminAttention200JSONResponse{Items: items, NextCursor: cursor, Total: total, CalculatedAt: tx.Now}, nil
}

func valueOrEmpty[T ~string](val *T) string {
	if val == nil {
		return ""
	}
	return string(*val)
}
