package server_test

import (
	"strings"
	"testing"

	"maxim/mockapi/internal/api"
	"maxim/mockapi/internal/seed"
)

func TestChannelAuthorMessages(t *testing.T) {
	e := newEnv(t)
	path := "/admin/channels/" + seed.ID(105).String()
	c := e.client(mod)
	r := e.do(c, "GET", path+"/contact-methods", nil, "")
	if r.status != 200 || strings.TrimSpace(string(r.body)) != `{"items":[{"method":"email"}]}` {
		t.Fatal(string(r.body))
	}
	post := func(method, text string) response {
		return e.doH(c, "POST", path+"/messages", map[string]string{"method": method, "text": text}, "", idem("contact-test"))
	}
	if r := post("max_bot", "hello"); r.status != 409 {
		t.Fatal(r.status)
	}
	for range 2 {
		if r := post("email", "hello"); r.status != 202 {
			t.Fatal(r.status, string(r.body))
		}
	}
	if r := post("email", "other"); r.status != 409 {
		t.Fatal(r.status)
	}
	if r := e.do(e.client(blg), "GET", path+"/contact-methods", nil, ""); r.status != 403 {
		t.Fatal(r.status)
	}
}

func TestChannelAuthorMessageHistory(t *testing.T) {
	e := newEnv(t)
	moderator, senior := e.client(mod), e.client(adm)
	path := "/admin/channels/" + seed.ID(105).String() + "/messages"
	for _, key := range []string{"older", "recent", "recent"} {
		r := e.doH(moderator, "POST", path, map[string]string{"method": "email", "text": key}, "", idem(key))
		expect(t, r, 202, "enqueue message")
	}
	var first, second api.ListAdminChannelMessages200JSONResponse
	r := e.do(moderator, "GET", path+"?limit=1", nil, "")
	r.json(t, &first)
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page: %s", r.body)
	}
	row := first.Items[0]
	if row.Text != "recent" || row.Status != "queued" || row.Method != "email" || row.ActorLabel != "m***@example.test" || row.CreatedAt.IsZero() {
		t.Fatalf("newest message: %+v", row)
	}
	// A newly inserted message must not shift the continuation page.
	expect(t, e.doH(senior, "POST", path, map[string]string{"method": "email", "text": "new"}, "", idem("new")), 202, "another message")
	e.do(senior, "GET", path+"?limit=1&cursor="+*first.NextCursor, nil, "").json(t, &second)
	if len(second.Items) != 1 || second.Items[0].Text != "older" || second.Items[0].ActorLabel != mod || second.NextCursor != nil {
		t.Fatalf("second page: %+v", second)
	}
	other := "/admin/channels/" + seed.ID(106).String() + "/messages"
	errorOf(t, e.do(moderator, "GET", other+"?cursor="+*first.NextCursor, nil, ""), 422, "validation_failed", "invalid_cursor")
	expect(t, e.do(e.client(blg), "GET", path, nil, ""), 403, "no author access to admin history")
}
