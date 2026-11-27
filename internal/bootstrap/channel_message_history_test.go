package bootstrap

import (
	"bytes"
	"testing"
	"time"

	"github.com/google/uuid"
	accountdomain "github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/apigen"
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/dbtest"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

func TestChannelMessageHistory(t *testing.T) {
	a := newTestApp(t)
	const authorEmail = "history-recipient@example.test"
	c, _ := a.newBlogger(authorEmail)
	mod := a.adminClient("history-operator@example.test", accountdomain.AdminModerator)
	senior := a.adminClient("history-viewer@example.test", accountdomain.AdminSenior)
	ch := a.discoverConnectionChannel(-191101, 8301)
	path := "/admin/channels/" + ch.String() + "/messages"
	read := func(client *client, url string) apigen.ListAdminChannelMessages200JSONResponse {
		t.Helper()
		r := client.do("GET", url, nil)
		expectStatus(t, r, 200, "message history")
		if bytes.Contains(r.body, []byte(authorEmail)) {
			t.Fatal("recipient exposed")
		}
		var p apigen.ListAdminChannelMessages200JSONResponse
		r.json(t, &p)
		return p
	}
	if p := read(mod, path); p.Items == nil || len(p.Items) != 0 || p.NextCursor != nil {
		t.Fatalf("empty history: %+v", p)
	}
	expectStatus(t, c.do("GET", path, nil), 403, "owner history")
	expectStatus(t, a.client().do("GET", path, nil), 401, "anonymous history")
	expectStatus(t, mod.do("GET", "/admin/channels/"+uuid.NewString()+"/messages", nil), 404, "unknown channel")
	expectStatus(t, mod.do("GET", path+"?cursor=broken", nil), 422, "invalid cursor")
	expectStatus(t, mod.do("GET", path+"?limit=101", nil), 422, "invalid limit")
	session, token := createConnection(t, c)
	a.startConnection(token, 8301)
	expectStatus(t, c.do("POST", "/blogger/channels/connections/"+session.String()+"/claim", map[string]any{"channel_id": ch}), 202, "claim")
	a.settle()
	if v := getConnection(t, c, session); v.Status != "connected" {
		t.Fatalf("connection: %+v", v)
	}
	other := a.discoverConnectionChannel(-191102, 8302)
	otherPath := "/admin/channels/" + other.String() + "/messages"
	authorMethods(t, mod, "/admin/channels/"+ch.String(), "email", "max_bot")
	queuedAt := a.clk.Now()
	send := func(text string) {
		t.Helper()
		expectStatus(t, mod.doKey("POST", path, text, map[string]string{"method": "email", "text": text}), 202, "queue message")
	}
	send("first")
	send("second")
	first := read(senior, path+"?limit=1")
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page: %+v", first)
	}
	m := first.Items[0]
	if m.Text != "second" || m.ActorLabel != "history-operator@example.test" || m.Method != "email" || m.Status != "queued" || !m.CreatedAt.Equal(queuedAt) {
		t.Fatalf("latest message: %+v", m)
	}
	expectStatus(t, mod.do("GET", otherPath+"?cursor="+*first.NextCursor, nil), 422, "cross-channel cursor")
	a.clk.Advance(time.Minute)
	send("third")
	a.settle()
	second := read(mod, path+"?limit=1&cursor="+*first.NextCursor)
	if len(second.Items) != 1 || second.NextCursor != nil {
		t.Fatalf("second page: %+v", second)
	}
	m = second.Items[0]
	if m.Text != "first" || m.Status != "sent" || !m.CreatedAt.Equal(queuedAt) || m.ActorLabel != "h***@example.test" {
		t.Fatalf("older message: %+v", m)
	}
	all := read(mod, path)
	if len(all.Items) != 3 || all.Items[0].Text != "third" || !all.Items[0].CreatedAt.Equal(a.clk.Now()) || all.Items[1].Status != "sent" {
		t.Fatalf("all messages: %+v", all)
	}
	if len(read(senior, otherPath).Items) != 0 {
		t.Fatal("cross-channel history")
	}
	send("revoked")
	if _, err := a.db.Owner.Exec(t.Context(), `UPDATE "user" SET email='updated-recipient@example.test' WHERE email=$1`, authorEmail); err != nil {
		t.Fatal(err)
	}
	a.settle()
	if _, err := a.db.Owner.Exec(t.Context(), `UPDATE "user" SET anonymized_at=$1 WHERE email='history-operator@example.test'`, a.clk.Now()); err != nil {
		t.Fatal(err)
	}
	last := read(senior, path+"?limit=1")
	if len(last.Items) != 1 || last.Items[0].Text != "revoked" || last.Items[0].Status != "suppressed" || last.Items[0].ActorLabel != "Администратор" {
		t.Fatalf("suppressed message: %+v", last)
	}
}

func TestChannelMessageHistoryLegacyTimestamp(t *testing.T) {
	a := newTestApp(t)
	ch := a.discoverConnectionChannel(-191103, 8302)
	_ = a.adminClient("history-migrate@example.test", accountdomain.AdminSenior)
	legacy := uuid.Must(uuid.NewV7())
	fallback := uuid.Must(uuid.NewV7())
	for {
		if err := db.MigrateURL(t.Context(), a.db.OwnerURL, dbtest.AppRole, db.MigrateDown, logx.Discard()); err != nil {
			t.Fatal(err)
		}
		var exists bool
		if err := a.db.Owner.QueryRow(t.Context(), `SELECT EXISTS(SELECT FROM information_schema.columns WHERE table_name='channel_author_message' AND column_name='created_at')`).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			break
		}
	}
	queuedAt := a.clk.Now().Add(-time.Hour)
	for _, id := range []uuid.UUID{legacy, fallback} {
		if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO channel_author_message(id,channel_id,admin_id,idempotency_key,method,body,recipient_hash,status)
			SELECT $1,$2,id,$3,'email','legacy body','test','sent' FROM "user" WHERE email='history-migrate@example.test'`, id, ch, id.String()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO audit_log(id,actor_type,action,object_type,object_id,data,created_at)
		VALUES($1,'admin','channel.author_message.queued','channel',$2,jsonb_build_object('message_id',$3::text),$4)`, uuid.New(), ch.String(), legacy.String(), queuedAt); err != nil {
		t.Fatal(err)
	}
	if err := db.MigrateURL(t.Context(), a.db.OwnerURL, dbtest.AppRole, db.MigrateUp, logx.Discard()); err != nil {
		t.Fatal(err)
	}
	sec, nsec := fallback.Time().UnixTime()
	for id, want := range map[uuid.UUID]time.Time{legacy: queuedAt, fallback: time.Unix(sec, nsec).Truncate(time.Millisecond)} {
		var got time.Time
		if err := a.db.Pool.QueryRow(t.Context(), "SELECT created_at FROM channel_author_message WHERE id=$1", id).Scan(&got); err != nil || !got.Equal(want) {
			t.Fatalf("legacy time %s: got %s want %s, err=%v", id, got, want, err)
		}
	}
	// The previous enqueue SQL omits created_at. After switching back it
	// still inserts, reads and updates a message on the expanded schema.
	id := uuid.Must(uuid.NewV7())
	var created, transactionTime time.Time
	if err := a.db.Pool.QueryRow(t.Context(), `INSERT INTO channel_author_message(id,channel_id,admin_id,idempotency_key,method,body,recipient_hash,status)
		SELECT $1,$2,id,$3,'email','old writer','hash','queued' FROM "user" WHERE email='history-migrate@example.test'
		RETURNING created_at, now()`, id, ch, id.String()).Scan(&created, &transactionTime); err != nil || !created.Equal(transactionTime) {
		t.Fatalf("old enqueue default: created=%s transaction=%s err=%v", created, transactionTime, err)
	}
	if tag, err := a.db.Pool.Exec(t.Context(), `UPDATE channel_author_message SET status='sent' WHERE id=$1 AND status='queued'`, id); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("old completion: %v %v", tag, err)
	}
}
