package bootstrap

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	account "github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/apigen"
)

func TestAdminWorkspaceHTTP(t *testing.T) {
	a := newTestApp(t)
	adv := a.advertiserClient("workspace-advertiser@example.test")
	blg := a.bloggerClient("workspace-blogger@example.test")
	order, placement := a.scheduledHTTP(adv, blg, "Организация в админке")
	blgOrg := a.orgOf("workspace-blogger@example.test")
	var publishAt time.Time
	if err := a.db.Pool.QueryRow(t.Context(), `SELECT publish_at FROM placement WHERE id=$1`, placement).Scan(&publishAt); err != nil {
		t.Fatal(err)
	}
	deadline := publishAt.Add(a.mods.placement.Config.Control.ScheduledGrace)
	// Simulate a delayed worker without allowing a normal publish between queue reads.
	if _, err := a.db.Pool.Exec(t.Context(), `UPDATE job SET run_at=$1 WHERE dedupe_key=$2 AND status='pending'`,
		deadline.Add(time.Hour), "publish:"+placement); err != nil {
		t.Fatal(err)
	}
	a.clk.Set(deadline.Add(-time.Second))
	mod := a.adminClient("workspace-mod@example.test", account.AdminModerator)
	senior := a.adminClient("workspace-senior@example.test", account.AdminSenior)

	var summary apigen.AdminOrganizationSummary
	mod.do(http.MethodGet, "/admin/organizations/"+blgOrg+"/summary", nil).json(t, &summary)
	if summary.Channels != 1 || summary.Blogger.Orders != 1 || summary.Blogger.Placements != 1 ||
		summary.Advertiser.Orders != 0 || summary.Invoices != nil || summary.Payouts != nil {
		t.Fatalf("moderator summary: %+v", summary)
	}
	senior.do(http.MethodGet, "/admin/organizations/"+blgOrg+"/summary", nil).json(t, &summary)
	if summary.Invoices == nil || summary.Payouts == nil {
		t.Fatalf("senior summary: %+v", summary)
	}
	list := "?organization_id=" + blgOrg + "&side=blogger"
	var channels page[apigen.AdminChannelListItem]
	mod.do(http.MethodGet, "/admin/channels?organization_id="+blgOrg, nil).json(t, &channels)
	if len(channels.Items) != 1 || channels.Total == nil || *channels.Total != summary.Channels {
		t.Fatalf("channels for blogger: %+v", channels)
	}
	var orders page[apigen.AdminOrderListItem]
	mod.do(http.MethodGet, "/admin/orders"+list+"&status=all", nil).json(t, &orders)
	if len(orders.Items) != 1 || orders.Items[0].Id.String() != order || *orders.Total != summary.Blogger.Orders {
		t.Fatalf("orders for blogger: %+v", orders)
	}
	var placements page[apigen.AdminPlacementListItem]
	mod.do(http.MethodGet, "/admin/placements"+list, nil).json(t, &placements)
	if len(placements.Items) != 1 || placements.Items[0].Id.String() != placement || *placements.Total != summary.Blogger.Placements {
		t.Fatalf("placements for blogger: %+v", placements)
	}
	mod.do(http.MethodGet, "/admin/placements?organization_id="+blgOrg+"&side=advertiser", nil).json(t, &placements)
	if len(placements.Items) != 0 {
		t.Fatalf("wrong side: %+v", placements)
	}

	read := func(client *client, query string) apigen.AdminAttentionPage {
		t.Helper()
		var out apigen.AdminAttentionPage
		resp := client.do(http.MethodGet, "/admin/attention"+query, nil)
		expectStatus(t, resp, http.StatusOK, "attention")
		resp.json(t, &out)
		return out
	}
	if before := read(mod, "?kind=placement"); len(before.Items) != 0 {
		t.Fatalf("early placement: %+v", before)
	}
	a.clk.Set(deadline)
	if at := read(mod, "?kind=placement"); len(at.Items) != 1 || at.Items[0].ObjectId.String() != placement {
		var status string
		var hasPublication bool
		if err := a.db.Pool.QueryRow(t.Context(), `SELECT p.status, EXISTS (SELECT 1 FROM publication pub WHERE pub.placement_id=p.id)
			FROM placement p WHERE p.id=$1`, placement).Scan(&status, &hasPublication); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("overdue placement: %+v, status=%s has publication=%t publish at=%s grace=%s", at, status, hasPublication, publishAt, a.mods.placement.Config.Control.ScheduledGrace)
	}

	bankID := uuid.New()
	if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO bank_transaction
		(id, bank_statement_id, external_id, operation_date, amount, match_status, created_at, updated_at)
		SELECT $1, id, $2, '2026-10-20', 100, 'unmatched', $3, $3 FROM bank_statement LIMIT 1`,
		bankID, bankID.String(), a.clk.Now()); err != nil {
		t.Fatal(err)
	}
	path := "/admin/bank-transactions/" + bankID.String()
	expectStatus(t, mod.do(http.MethodGet, path, nil), http.StatusForbidden, "moderator bank detail")
	expectStatus(t, senior.do(http.MethodGet, path, nil), http.StatusOK, "senior bank detail")
	if got := read(mod, "?kind=bank_transaction"); *got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("moderator can see financial work: %+v", got)
	}
	got := read(senior, "?limit=1")
	if got.NextCursor == nil || len(got.Items) != 1 || got.Items[0].ObjectId.String() != placement {
		t.Fatalf("first page: %+v", got)
	}
	next := read(senior, "?limit=1&cursor="+*got.NextCursor)
	if len(next.Items) != 1 || next.Items[0].ObjectId != bankID {
		t.Fatalf("second page: %+v", next)
	}
	expectStatus(t, senior.do(http.MethodPost, path+"/ignore", map[string]string{"reason": "Постороннее поступление"}), http.StatusOK, "ignore")
	if after := read(senior, "?kind=bank_transaction"); *after.Total != 0 {
		t.Fatalf("resolved bank item: %+v", after)
	}
}

func TestAdminAttentionSupportDeadline(t *testing.T) {
	cfg := testConfig()
	cfg.SupportMAX = SupportMAXConfig{Enabled: true, BotUserID: 100, WebhookPathSecret: testWebhookPath, WebhookSecret: testWebhookSecret}
	a := newTestAppWith(t, cfg)
	mod := a.adminClient("workspace-support@example.test", account.AdminModerator)
	now := a.clk.Now()
	id := uuid.New()
	if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO support_conversation
		(id, bot_id, max_user_id, last_sequence, last_incoming, answered_through, created_at, updated_at)
		VALUES ($1, '100', '104', 2, 2, 0, $2, $3)`, id, now.Add(-time.Hour), now); err != nil {
		t.Fatal(err)
	}
	for i, at := range []time.Time{now.Add(-time.Hour), now.Add(-time.Minute)} {
		if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO support_message
			(id, conversation_id, sequence, direction, status, bot_id, event_at, created_at, updated_at)
			VALUES ($1, $2, $3, 'inbound', 'sent', '100', $4, $4, $4)`, uuid.New(), id, i+1, at); err != nil {
			t.Fatal(err)
		}
	}
	var result apigen.AdminAttentionPage
	url := "/admin/attention?kind=support"
	mod.do(http.MethodGet, url, nil).json(t, &result)
	if len(result.Items) != 1 || result.Items[0].ObjectId != id || result.Items[0].DueAt == nil || !result.Items[0].DueAt.Equal(now) {
		t.Fatalf("first incoming determines due time: %+v", result)
	}
	if _, err := a.db.Pool.Exec(t.Context(), `UPDATE support_conversation SET answered_through=2 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	mod.do(http.MethodGet, url, nil).json(t, &result)
	if len(result.Items) != 0 {
		t.Fatalf("answered thread still listed: %+v", result)
	}
}
