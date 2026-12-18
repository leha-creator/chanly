package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/seed"
)

func TestAdminAttentionSources(t *testing.T) {
	e := newEnv(t)
	tx, done := e.st.Begin(context.Background())
	placement, err := tx.Placement(seed.PlacementScheduled)
	if err != nil {
		done()
		t.Fatal(err)
	}
	stalled := tx.Now.Add(-10 * time.Minute)
	placement.PublishAt = &stalled
	done()

	var result api.AdminAttentionPage
	for _, kind := range []string{"placement", "order", "bank_transaction", "ord", "payout", "support"} {
		if kind == "order" {
			r := e.do(e.client(adm), http.MethodGet, "/admin/attention?kind=order", nil, "")
			if r.status != http.StatusUnprocessableEntity {
				t.Fatalf("unknown kind: %d", r.status)
			}
			continue
		}
		e.do(e.client(adm), http.MethodGet, "/admin/attention?kind="+kind, nil, "").json(t, &result)
		if len(result.Items) == 0 {
			t.Fatalf("no fixture for %s", kind)
		}
		for _, row := range result.Items {
			if string(row.Kind) != kind {
				t.Fatalf("incorrect filter %s: %+v", kind, row)
			}
		}
	}
	e.do(e.client(mod), http.MethodGet, "/admin/attention?kind=payout", nil, "").json(t, &result)
	if result.Total == nil || *result.Total != 0 || len(result.Items) != 0 {
		t.Fatalf("financial data exposed: %+v", result)
	}
}

func TestAdminSupportAccountLinks(t *testing.T) {
	e := newEnv(t)
	for id, expected := range map[string]bool{
		"019a9000-0000-7000-8000-000000001202": false,
		"019a9000-0000-7000-8000-000000001203": true,
	} {
		var detail api.SupportConversation
		e.do(e.client(adm), http.MethodGet, "/admin/support/conversations/"+id, nil, "").json(t, &detail)
		if (detail.LinkedUserId != nil) != expected {
			t.Fatalf("unexpected link for %s: %+v", id, detail.LinkedUserId)
		}
		if expected {
			var account api.AdminUserDetail
			e.do(e.client(adm), http.MethodGet, "/admin/users/"+detail.LinkedUserId.String(), nil, "").json(t, &account)
			if account.SupportConversationId == nil || account.SupportConversationId.String() != id {
				t.Fatalf("missing link back: %+v", account.SupportConversationId)
			}
		}
	}
}
