package server_test

import (
	"context"
	"testing"

	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/seed"
)

func TestChannelDraftSubmission(t *testing.T) {
	e := newEnv(t)
	owner, moderator := e.client(blg), e.client(mod)
	id := seed.ID(105)
	path := "/blogger/channels/" + id.String()
	submit := map[string]any{"submit_for_moderation": true}
	patch := func(body map[string]any) response { return e.do(owner, "PATCH", path, body, "") }
	invalid := func(r response, field, reason string) {
		t.Helper()
		er := errorOf(t, r, 422, "validation_failed", reason)
		if er.Error.Details["field"] != field {
			t.Fatalf("field: %s", r.body)
		}
	}
	assertStatus := func(r response, status string) {
		t.Helper()
		expect(t, r, 200, status)
		var b api.BloggerChannel
		r.json(t, &b)
		if string(b.Status) != status {
			t.Fatalf("got %s, want %s", b.Status, status)
		}
	}
	counter := func() int {
		var b api.AdminCounters
		e.do(moderator, "GET", "/admin/counters", nil, "").json(t, &b)
		return b.ChannelsModeration
	}
	before := counter()
	invalid(patch(submit), "category_id", "required")
	assertStatus(patch(map[string]any{"category_id": seed.ID(201), "description": ""}), "draft")
	invalid(patch(submit), "prices", "required")
	mixed := []api.ChannelPriceInput{
		{FormatId: "f_1_24", Amount: 10_000, IsEnabled: true},
		{FormatId: "f_2_48", Amount: 9999, IsEnabled: true},
	}
	assertStatus(patch(map[string]any{"prices": mixed}), "draft")
	invalid(patch(submit), "prices", "out_of_range")
	assertStatus(patch(map[string]any{"prices": []any{}}), "draft")
	tx, done := e.st.Begin(context.Background())
	ch, err := tx.Channel(id)
	if err != nil {
		t.Fatal(err)
	}
	ch.Subscribers = 10_001
	done()
	prices := []api.ChannelPriceInput{{FormatId: "f_1_24", Amount: 10_000, IsEnabled: true}}
	invalid(patch(map[string]any{"submit_for_moderation": true, "prices": prices}), "rkn_number", "required")
	var stored api.BloggerChannel
	e.do(owner, "GET", path, nil, "").json(t, &stored)
	if len(stored.Prices) > 0 || counter() != before {
		t.Fatal("failed submission changed prices or queue count")
	}
	assertStatus(patch(map[string]any{"prices": prices, "rkn_number": "first"}), "draft")
	tx, done = e.st.Begin(context.Background())
	ch.RknStatus = "rejected"
	done()
	invalid(patch(map[string]any{"submit_for_moderation": true, "rkn_number": " first "}), "rkn_number", "rejected")
	r := patch(map[string]any{"submit_for_moderation": true, "rkn_number": "corrected"})
	assertStatus(r, "moderation")
	r.json(t, &stored)
	if stored.RknStatus != "pending" || counter() != before+1 {
		t.Fatal("pending RKN submission did not enter the moderation queue")
	}
	errorOf(t, patch(submit), 409, "conflict", "")
	invalid(e.do(owner, "PUT", path+"/prices", map[string]any{"prices": []any{}}, ""), "prices", "minItems")
	prices[0].IsEnabled = false
	invalid(e.do(owner, "PUT", path+"/prices", map[string]any{"prices": prices}, ""), "prices", "required")

	tx, done = e.st.Begin(context.Background())
	ch.BotPermissions = []string{"write"}
	tx.RecheckChannel(ch)
	done()
	invalid(patch(submit), "bot_permissions", "missing_rights")
	tx, done = e.st.Begin(context.Background())
	ch.BotPermissions = []string{"write", "delete"}
	tx.RecheckChannel(ch)
	done()
	assertStatus(e.do(owner, "GET", path, nil, ""), "draft")
	if counter() != before {
		t.Fatal("restored rights submitted a channel automatically")
	}
	path = "/blogger/channels/" + seed.ID(106).String()
	assertStatus(patch(map[string]any{"description": "Исправлено"}), "rejected")
	assertStatus(patch(submit), "moderation")
}
