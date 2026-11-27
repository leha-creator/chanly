package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	accountdomain "github.com/leha-creator/chanly/internal/account/domain"
	"github.com/leha-creator/chanly/internal/integration/telegram"
	"github.com/leha-creator/chanly/internal/notification/notificationtest"
	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/dbtest"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/internal/platform/outbound"
)

func authorMethods(t *testing.T, c *client, path string, want ...string) {
	t.Helper()
	r := c.do("GET", path+"/contact-methods", nil)
	expectStatus(t, r, 200, "contact methods")
	rows := []map[string]string{}
	for _, m := range want {
		rows = append(rows, map[string]string{"method": m})
	}
	expected, _ := json.Marshal(map[string]any{"items": rows})
	if !bytes.Equal(bytes.TrimSpace(r.body), expected) {
		t.Fatalf("methods: %s want %s", r.body, expected)
	}
}

type authorTelegramCaller func(context.Context, outbound.Call) (outbound.Response, error)

func (f authorTelegramCaller) Do(ctx context.Context, call outbound.Call) (outbound.Response, error) {
	return f(ctx, call)
}

func TestChannelAuthorMessageDelivery(t *testing.T) {
	a := newTestAppWith(t, telegramTestConfig())
	// Exercise the worker's configured Telegram adapter. Capture only its outgoing
	// HTTP call. The separate confirmation message also stays local.
	a.mods.notification.Telegram = &notificationtest.Delivery{}
	type telegramMessage struct {
		ChatID int64  `json:"chat_id"`
		Text   string `json:"text"`
	}
	var telegramCalls []telegramMessage
	tg := a.mods.channel.AuthorDelivery.Telegram.(*telegram.Client)
	tg.Outbound = authorTelegramCaller(func(_ context.Context, call outbound.Call) (outbound.Response, error) {
		var msg telegramMessage
		raw, err := json.Marshal(call.Body)
		if err != nil || json.Unmarshal(raw, &msg) != nil || call.Operation != "sendMessage" || !call.NoRetry || !call.Sensitive {
			t.Error("unexpected Telegram call")
		}
		telegramCalls = append(telegramCalls, msg)
		return outbound.Response{Status: 200, Body: []byte(`{"ok":true,"result":{"message_id":1}}`)}, nil
	})
	const email = "channel.author@example.test"
	c, org := a.newBlogger(email)
	mod := a.adminClient("operator@example.test", accountdomain.AdminModerator)
	senior := a.adminClient("senior.author@example.test", accountdomain.AdminSenior)
	channel := a.discoverConnectionChannel(-1190, 5101)
	path := "/admin/channels/" + channel.String()
	authorMethods(t, mod, path)
	conn, token := createConnection(t, c)
	a.startConnection(token, 5101)
	expectStatus(t, c.do("POST", "/blogger/channels/connections/"+conn.String()+"/claim", map[string]any{"channel_id": channel}), 202, "claim")
	a.settle()
	// The session can be cleaned. A different organization member and the actor
	// who added the bot are not the message recipient.
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Owner.Exec(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("DELETE FROM channel_connection WHERE id=$1", conn)
	exec("UPDATE channel SET status='moderation',added_by_max_user_id=7999 WHERE id=$1", channel)
	other := uuid.New()
	exec(`INSERT INTO "user"(id,email,status,created_at,updated_at) VALUES($1,'other.member@example.test','active',$2,$2)`, other, a.clk.Now())
	exec("INSERT INTO organization_member(id,organization_id,user_id,role,created_at,updated_at) VALUES($1,$2,$3,'owner',$4,$4)", uuid.New(), org, other, a.clk.Now())
	authorMethods(t, senior, path, "email", "max_bot")
	telegramStart(t, a, createTelegramBot(t, c).BotUrl, 8101, 123)
	authorMethods(t, mod, path, "email", "max_bot", "telegram_bot")
	const body = "Текст модератора <&> 🐝"
	post := func(client *client, key, method, text string) response {
		return client.doKey("POST", path+"/messages", key, map[string]string{"method": method, "text": text})
	}
	for _, method := range []string{"email", "max_bot", "telegram_bot"} {
		results := make(chan response, 2)
		for range 2 {
			go func() { results <- post(mod, method, method, body) }()
		}
		for range 2 {
			r := <-results
			expectStatus(t, r, 202, method)
			if string(bytes.TrimSpace(r.body)) != `{"status":"queued"}` {
				t.Fatal(string(r.body))
			}
		}
	}
	expectStatus(t, post(mod, "email", "email", "другой текст"), 409, "changed replay")
	expectStatus(t, post(mod, "email", "max_bot", body), 409, "changed method")
	expectStatus(t, post(c, "forbidden", "email", body), 403, "blogger")
	expectStatus(t, post(mod, "long", "email", strings.Repeat("я", 2001)), 422, "long text")
	expectStatus(t, post(mod, "empty", "email", ""), 422, "empty")
	expectStatus(t, post(mod, " ", "email", body), 422, "blank key")
	expectStatus(t, mod.do("POST", path+"/messages", map[string]string{"method": "email", "text": body}), 422, "missing key")
	a.settle()
	var delivered []string
	for _, m := range a.mail.Notifications() {
		if m.Text == body {
			if !strings.Contains(m.HTML, "&lt;&amp;&gt;") {
				t.Fatal("missing escaped HTML body")
			}
			delivered = append(delivered, m.To)
		}
	}
	if !reflect.DeepEqual(delivered, []string{email}) {
		t.Fatal("email targets", delivered)
	}
	var maxTargets, telegramTargets []int64
	for _, m := range a.maxFake().Sent() {
		if m.Text == body {
			maxTargets = append(maxTargets, m.UserID)
		}
	}
	for _, m := range telegramCalls {
		if m.Text == body {
			telegramTargets = append(telegramTargets, m.ChatID)
		}
	}
	if !reflect.DeepEqual(maxTargets, []int64{5101}) || !reflect.DeepEqual(telegramTargets, []int64{8101}) {
		t.Fatal("bot targets", maxTargets, telegramTargets)
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := a.db.Pool.QueryRow(t.Context(), q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count("SELECT count(*) FROM channel_author_message WHERE status='sent'") != 3 ||
		count(`SELECT count(*) FROM audit_log a JOIN "user" u ON u.id=a.actor_user_id WHERE a.action='channel.author_message.queued' AND a.actor_type='admin' AND u.email='operator@example.test'`) != 3 ||
		count("SELECT count(*) FROM audit_log WHERE action='channel.author_message.sent'") != 3 {
		t.Fatal("missing delivery or audit")
	}
	expectStatus(t, post(mod, "email", "email", body), 202, "completed replay")
	// An explicit binding to the same MAX is still one method.
	bindMAXBot(t, a, c, 5101)
	authorMethods(t, mod, path, "email", "max_bot", "telegram_bot")
	for _, method := range []string{"max_bot", "telegram_bot", "email"} {
		expectStatus(t, post(senior, "revoke-"+method, method, "не отправлять"), 202, "queued before revoke")
	}
	expectStatus(t, c.do("DELETE", "/me/max-bot", nil), 204, "MAX disconnect")
	expectStatus(t, c.do("DELETE", "/me/telegram-bot", nil), 204, "Telegram disconnect")
	exec(`UPDATE "user" SET email='changed.author@example.test' WHERE email=$1`, email)
	authorMethods(t, senior, path, "email")
	expectStatus(t, post(senior, "new", "max_bot", body), 409, "unavailable")
	a.settle()
	if count("SELECT count(*) FROM channel_author_message WHERE status='suppressed'") != 3 {
		t.Fatal("queued recipients changed")
	}
	if count("SELECT count(*) FROM job WHERE kind='send_channel_author_message'") != 6 {
		t.Fatal("duplicate job")
	}
	boundary := strings.Repeat("🟢", 2000)
	expectStatus(t, post(mod, "role-change", "email", boundary), 202, "2000 characters")
	exec(`UPDATE "user" SET admin_role=NULL WHERE email='operator@example.test'`)
	a.settle()
	if count("SELECT count(*) FROM channel_author_message WHERE idempotency_key='role-change' AND status='suppressed'") != 1 {
		t.Fatal("revoked admin still delivered")
	}
	if count(`SELECT count(*) FROM audit_log WHERE action LIKE 'channel.author_message.%' AND data::text LIKE '%Текст модератора%'`) != 0 {
		t.Fatal("body in audit")
	}
	// A lost membership invalidates all methods even if another owner remains.
	exec("DELETE FROM organization_member WHERE organization_id=$1 AND user_id<>$2", org, other)
	authorMethods(t, senior, path)
}

// Reapply the migration to records created by the real onboarding flows, with
// one completed session surviving the retention job and another already gone.
func TestChannelAuthorMessageLegacyBackfill(t *testing.T) {
	a := newTestApp(t)
	c, org := a.newBlogger("legacy.author@example.test")
	mod := a.adminClient("legacy.operator@example.test", accountdomain.AdminModerator)
	dialog := func(chat int64) (uuid.UUID, uuid.UUID) {
		ch := a.discoverConnectionChannel(chat, 5101)
		session, token := createConnection(t, c)
		a.startConnection(token, 5101)
		expectStatus(t, c.do("POST", "/blogger/channels/connections/"+session.String()+"/claim",
			map[string]any{"channel_id": ch}), 202, "claim")
		a.settle()
		return ch, session
	}
	kept, _ := dialog(-1131)
	cleaned, session := dialog(-1132)
	named := a.discoverConnectionChannel(-1133, 7001)
	createNamedConnection(t, c, "-1133")
	a.settle()
	code := a.moderatedChannel(c, -1134, 2000)
	a.clk.Advance(time.Second)
	member := a.client()
	member.login("second.issuer@example.test")
	if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO organization_member(id,organization_id,user_id,role,created_at,updated_at)
		SELECT $1,$2,id,'owner',$3,$3 FROM "user" WHERE email='second.issuer@example.test'`, uuid.New(), org, a.clk.Now()); err != nil {
		t.Fatal(err)
	}
	ambiguous := a.moderatedChannel(member, -1135, 2000)
	if _, err := a.db.Pool.Exec(t.Context(), "DELETE FROM channel_connection WHERE id=$1", session); err != nil {
		t.Fatal(err)
	}
	for {
		var exists bool
		if err := a.db.Owner.QueryRow(t.Context(), "SELECT to_regclass('channel_author') IS NOT NULL").Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			break
		}
		if err := db.MigrateURL(t.Context(), a.db.OwnerURL, dbtest.AppRole, db.MigrateDown, logx.Discard()); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.MigrateURL(t.Context(), a.db.OwnerURL, dbtest.AppRole, db.MigrateUp, logx.Discard()); err != nil {
		t.Fatal(err)
	}
	authorMethods(t, mod, "/admin/channels/"+kept.String(), "email", "max_bot")
	authorMethods(t, mod, "/admin/channels/"+cleaned.String(), "email")
	authorMethods(t, mod, "/admin/channels/"+named.String(), "email")
	authorMethods(t, mod, "/admin/channels/"+code, "email")
	authorMethods(t, mod, "/admin/channels/"+ambiguous)
}

func TestChannelAuthorMessageCodeLink(t *testing.T) {
	a := newTestApp(t)
	c, _ := a.newBlogger("code.author@example.test")
	channel := a.moderatedChannel(c, -882, 2000)
	mod := a.adminClient("code.operator@example.test", accountdomain.AdminModerator)
	path := "/admin/channels/" + channel
	authorMethods(t, mod, path, "email") // public channel post proves no personal MAX
	bindMAXBot(t, a, c, 777)
	authorMethods(t, mod, path, "email", "max_bot")
	// A conflicting settings binding on another user makes the shared target ambiguous.
	if _, err := a.db.Pool.Exec(t.Context(), `INSERT INTO user_notification_max_bot(user_id,max_user_id,connected_at) SELECT id,777,$1 FROM "user" WHERE email='code.operator@example.test'`, a.clk.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	authorMethods(t, mod, path, "email")
}
