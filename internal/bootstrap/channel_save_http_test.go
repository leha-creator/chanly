package bootstrap

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	accountdomain "github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/channel/channeltest"
)

func TestChannelSubmissionHTTP(t *testing.T) {
	a := newTestApp(t)
	blg := a.bloggerClient("submit-channel@example.test")
	mod := a.adminClient("submit-moderator@example.test", accountdomain.AdminModerator)
	id := a.draftChannel(blg, -80000000822, 10001)
	path := "/blogger/channels/" + id
	checkQueue := func(want int) {
		t.Helper()
		r := mod.do(http.MethodGet, "/admin/channels?status=moderation", nil)
		expectStatus(t, r, http.StatusOK, "moderation queue")
		var list struct{ Items []channelView }
		r.json(t, &list)
		if len(list.Items) != want || (want == 1 && list.Items[0].ID != id) {
			t.Fatalf("queue: %s", r.body)
		}
		r = mod.do(http.MethodGet, "/admin/counters", nil)
		expectStatus(t, r, http.StatusOK, "admin counters")
		var counters apigen.AdminCounters
		r.json(t, &counters)
		if counters.ChannelsModeration != want {
			t.Fatalf("expected %d moderation, got %s", want, r.body)
		}
	}
	checkInvalid := func(r response, field, reason string) {
		t.Helper()
		expectStatus(t, r, http.StatusUnprocessableEntity, "submission validation")
		if code, d := r.errorCode(t); code != "validation_failed" || d["field"] != field || d["reason"] != reason {
			t.Fatalf("expected %s/%s: %s", field, reason, r.body)
		}
	}
	price := []map[string]any{{"format_id": "f_1_24", "amount": 300000, "is_enabled": true}}
	checkQueue(0)
	expectStatus(t, mod.do(http.MethodPost, "/admin/channels/"+id+"/approve", nil), http.StatusConflict, "approve draft")
	checkInvalid(blg.do(http.MethodPatch, path, map[string]any{"submit_for_moderation": true}), "category_id", "required")
	checkInvalid(blg.do(http.MethodPatch, path, map[string]any{
		"category_id": channeltest.CategoryFood, "prices": price, "submit_for_moderation": true,
	}), "rkn_number", "required")
	var draft apigen.BloggerChannel
	r := blg.do(http.MethodGet, path, nil)
	expectStatus(t, r, http.StatusOK, "get draft after invalid submission")
	r.json(t, &draft)
	if draft.CategoryId != nil || len(draft.Prices) != 0 || draft.Status != "draft" {
		t.Fatalf("submission partly applied: %s", r.body)
	}
	expectStatus(t, blg.do(http.MethodPatch, path, map[string]any{
		"category_id": channeltest.CategoryFood, "rkn_number": "4930000777",
	}), http.StatusOK, "save profile with no prices")
	checkInvalid(blg.do(http.MethodPatch, path, map[string]any{"submit_for_moderation": true}), "prices", "required")
	expectStatus(t, blg.do(http.MethodPut, path+"/prices", map[string]any{"prices": price}), http.StatusOK, "save prices on draft")
	// A legacy draft can contain prices saved under a lower environment floor.
	if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO channel_price
		(id,channel_id,format_id,amount,is_enabled,created_at,updated_at)
		VALUES ($1,$2,'f_2_48',100,true,now(),now())`, uuid.New(), id); err != nil {
		t.Fatal(err)
	}
	checkInvalid(blg.do(http.MethodPatch, path, map[string]any{"submit_for_moderation": true}), "prices", "out_of_range")
	checkQueue(0)
	corrected := []map[string]any{
		{"format_id": "f_1_24", "amount": 300000, "is_enabled": true},
		{"format_id": "f_2_48", "amount": 400000, "is_enabled": true},
	}
	expectStatus(t, blg.do(http.MethodPut, path+"/prices", map[string]any{"prices": corrected}), http.StatusOK, "fix old price")
	r = blg.do(http.MethodPatch, path, map[string]any{"submit_for_moderation": true})
	expectStatus(t, r, http.StatusOK, "submit saved draft")
	var submitted apigen.BloggerChannel
	r.json(t, &submitted)
	if submitted.Status != "moderation" || submitted.RknStatus != "pending" {
		t.Fatalf("submission: %s", r.body)
	}
	expectStatus(t, blg.do(http.MethodPatch, path, map[string]any{"submit_for_moderation": true}), http.StatusConflict, "duplicate submission")
	checkInvalid(blg.do(http.MethodPut, path+"/prices", map[string]any{
		"prices": []map[string]any{{"format_id": "f_1_24", "amount": 300000, "is_enabled": false}},
	}), "prices", "required")
	checkQueue(1)
	expectStatus(t, mod.do(http.MethodPost, "/admin/channels/"+id+"/reject", map[string]any{"reason": "Уточните цену"}), http.StatusOK, "reject submission")
	expectStatus(t, blg.do(http.MethodPatch, path, map[string]any{"prices": []any{}}), http.StatusOK, "clear rejected prices")
	checkInvalid(blg.do(http.MethodPatch, path, map[string]any{"submit_for_moderation": true}), "prices", "required")
	checkQueue(0)
	expectStatus(t, mod.do(http.MethodPost, "/admin/channels/"+id+"/rkn-check", map[string]any{"result": "rejected"}), http.StatusOK, "reject RKN number")
	checkInvalid(blg.do(http.MethodPatch, path, map[string]any{
		"rkn_number": "4930000777", "prices": price, "submit_for_moderation": true,
	}), "rkn_number", "rejected")
	r = blg.do(http.MethodPatch, path, map[string]any{"rkn_number": "4930000778", "prices": price, "submit_for_moderation": true})
	expectStatus(t, r, http.StatusOK, "atomic resubmission with corrected RKN number")
	r.json(t, &submitted)
	if submitted.Status != "moderation" || submitted.RknStatus != "pending" {
		t.Fatalf("resubmission: %s", r.body)
	}
	checkQueue(1)
}

func TestChannelSaveHTTP(t *testing.T) {
	a := newTestApp(t)
	blg := a.bloggerClient("atomic-channel@example.ru")
	id := a.moderatedChannel(blg, -80000000821, 100)
	path := "/blogger/channels/" + id
	prices := []map[string]any{{"format_id": "f_2_48", "amount": 400000, "is_enabled": true}}
	var saved apigen.BloggerChannel
	r := blg.do(http.MethodPatch, path, map[string]any{"description": "saved together", "prices": prices})
	r.json(t, &saved)
	if r.status != http.StatusOK || saved.Description == nil || *saved.Description != "saved together" || len(saved.Prices) != 1 || saved.Prices[0].FormatId != "f_2_48" {
		t.Fatalf("atomic response: %d %s", r.status, r.body)
	}
	for _, bad := range []map[string]any{
		{"description": "must roll back", "prices": []map[string]any{{"format_id": "f_1_24", "amount": 1, "is_enabled": true}}},
		{"category_id": uuid.NewString(), "prices": []map[string]any{{"format_id": "f_1_24", "amount": 300000, "is_enabled": true}}},
		{"description": "must roll back", "prices": nil},
	} {
		if r := blg.do(http.MethodPatch, path, bad); r.status != http.StatusUnprocessableEntity {
			t.Fatalf("invalid: %d %s", r.status, r.body)
		}
		r := blg.do(http.MethodGet, path, nil)
		var got apigen.BloggerChannel
		r.json(t, &got)
		if got.Description == nil || *got.Description != *saved.Description || len(got.Prices) != 1 || got.Prices[0].FormatId != "f_2_48" {
			t.Fatalf("partial result: %s", r.body)
		}
	}
	// Old PATCH preserves prices. A queued channel must retain an enabled price.
	r = blg.do(http.MethodPatch, path, map[string]any{"description": "legacy patch"})
	r.json(t, &saved)
	if r.status != http.StatusOK || len(saved.Prices) != 1 {
		t.Fatalf("old PATCH: %d %s", r.status, r.body)
	}
	r = blg.do(http.MethodPatch, path, map[string]any{"prices": []any{}})
	expectStatus(t, r, http.StatusUnprocessableEntity, "clear prices in moderation")
	// Legacy PUT remains available.
	if r := blg.do(http.MethodPut, path+"/prices", map[string]any{"prices": prices}); r.status != http.StatusOK {
		t.Fatalf("old PUT: %d %s", r.status, r.body)
	}
	channeltest.Approve(t, a.db.Pool, uuidOf(t, id))
	r = blg.do(http.MethodPatch, path, map[string]any{"prices": []any{}, "rkn_number": "different"})
	if r.status != http.StatusUnprocessableEntity {
		t.Fatalf("active empty: %d %s", r.status, r.body)
	}
	other := a.bloggerClient("atomic-foreign@example.ru")
	if r := other.do(http.MethodPatch, path, map[string]any{"prices": prices}); r.status != http.StatusNotFound {
		t.Fatalf("foreign: %d %s", r.status, r.body)
	}
	for _, status := range []string{"blocked", "disconnected"} {
		if _, err := a.db.Owner.Exec(t.Context(), `UPDATE channel SET status=$2 WHERE id=$1`, id, status); err != nil {
			t.Fatal(err)
		}
		if r := blg.do(http.MethodPatch, path, map[string]any{"description": "invalid state", "prices": prices}); r.status != http.StatusConflict {
			t.Fatalf("%s: %d %s", status, r.status, r.body)
		}
	}
	// An unclaimed channel has no organization by database invariant: cabinet
	// access is 404, while domain editing is independently rejected as not editable.
	if _, err := a.db.Owner.Exec(t.Context(), `UPDATE channel SET status='unclaimed', organization_id=NULL, unclaimed_since=now() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if r := blg.do(http.MethodPatch, path, map[string]any{"prices": prices}); r.status != http.StatusNotFound {
		t.Fatalf("unowned channel: %d %s", r.status, r.body)
	}
}
