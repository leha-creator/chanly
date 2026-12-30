package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestActNoticeOnlyPersonalMaxAndCabinet(t *testing.T) {
	owner, member, id := uuid.New(), uuid.New(), uuid.New()
	n := Notice{Template: "payout.act_required", Role: RoleBlogger, ObjectType: "payout", ObjectID: id.String(), OrganizationID: uuid.New(), Key: "payout.act_required:" + id.String()}
	legacy := int64(45)
	a := Audience{UserIDs: []uuid.UUID{owner, member}, MaxUserID: &legacy, MAXUsers: map[uuid.UUID]int64{member: 14}, TelegramUsers: map[uuid.UUID]int64{owner: 5}}
	rows, err := Plan(n, a, uuid.New, time.Now())
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows %d, err %v", len(rows), err)
	}
	for _, r := range rows {
		if r.DedupeKey == nil || *r.DedupeKey != n.Key || r.Link() != "/blg/payouts?payout="+id.String() {
			t.Fatal("missing payout key or link")
		}
		if r.Channel == ChannelCabinet {
			continue
		}
		if r.Channel != ChannelMaxBot || r.UserID != member || r.MaxUserID == nil || *r.MaxUserID != 14 {
			t.Fatal("unexpected recipient")
		}
	}
	a.MAXUsers = nil
	rows, err = Plan(n, a, uuid.New, time.Now())
	if err != nil || len(rows) != 2 {
		t.Fatal("legacy channel binding should not receive a personal act")
	}
	settings := DefaultSettings()
	settings.Delivery = []Preference{{"blogger.payouts", "*", "max_bot", false}}
	if !settings.Enabled("blogger.payouts", n.Template, "max_bot") || settings.Enabled("blogger.payouts", "payout.sent", "max_bot") {
		t.Fatal("mandatory override must be limited to signing")
	}
}
