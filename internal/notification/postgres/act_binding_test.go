package postgres_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/leha-creator/chanly/internal/notification/domain"
	"github.com/leha-creator/chanly/internal/notification/notificationtest"
	"github.com/leha-creator/chanly/internal/notification/postgres"
	"github.com/leha-creator/chanly/internal/platform/dbtest"
	"github.com/leha-creator/chanly/internal/platform/logx"
)

func TestActNoticeAfterPersonalConnection(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	store := postgres.New(d.Pool, logx.Discard())
	org, user, _ := notificationtest.Organization(t, d.Pool)
	payout := uuid.NewString()
	kind := "payout"
	n := cabinet(user, t0, "payout.act_required:"+payout)
	n.OrganizationID, n.ObjectType, n.ObjectID, n.Template = &org, &kind, &payout, "payout.act_required"
	if _, err := store.Insert(ctx, []domain.Notification{n}); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		rows, err := store.PendingMAXActs(ctx)
		if err != nil || len(rows) != want || (want == 1 && rows[0].ID != n.ID) {
			t.Fatalf("pending %d want %d err %v", len(rows), want, err)
		}
	}
	check(0)
	if _, err := d.Pool.Exec(ctx, `INSERT INTO user_notification_max_bot(user_id,max_user_id,connected_at) VALUES ($1,42,now())`, user); err != nil {
		t.Fatal(err)
	}
	check(1)
	maxID := int64(42)
	msg := n
	msg.ID, msg.Channel, msg.MaxUserID, msg.Status, msg.SentAt = uuid.New(), domain.ChannelMaxBot, &maxID, domain.StatusPending, nil
	if _, err := store.Insert(ctx, []domain.Notification{msg}); err != nil {
		t.Fatal(err)
	}
	check(0)
}
