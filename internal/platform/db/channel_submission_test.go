package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/dbtest"
	"github.com/leha-creator/chanly/internal/platform/ids"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/migrations"
)

func TestChannelSubmissionMigration(t *testing.T) {
	d := dbtest.New(t)
	ctx := context.Background()
	log := logx.Discard()
	for {
		var version int
		if err := d.Owner.QueryRow(ctx, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`).Scan(&version); err != nil {
			t.Fatal(err)
		}
		if version <= 113 {
			break
		}
		if err := db.MigrateURL(ctx, d.OwnerURL, dbtest.AppRole, db.MigrateDown, log); err != nil {
			t.Fatal(err)
		}
	}
	// d9633887 and e85eadcc both had migration 113 and no storage bridge.
	owner := stdlib.OpenDBFromPool(d.Owner)
	defer owner.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, owner, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ApplyVersion(ctx, 99, false); err != nil {
		t.Fatal(err)
	}
	// Keep the old session and its prepared projections across the deploy.
	old, err := pgx.Connect(ctx, d.AppURL)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close(ctx)
	if _, err := old.Prepare(ctx, "old_channel", `SELECT status,status_before_disconnect FROM channel WHERE id=$1`); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.Owner.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	setPrice := func(id, format string, amount int) {
		t.Helper()
		exec(`INSERT INTO channel_price (id,channel_id,format_id,amount,is_enabled,created_at,updated_at)
			VALUES ($1,$2,$3,$4,true,now(),now())`, ids.New(), id, format, amount)
	}
	type profile struct {
		subs   int
		number string
		rkn    string
		price  int
		rights bool
		state  string
	}
	profiles := []profile{
		{50, "", "not_required", 5, true, "moderation"},
		{51, "\u00a0", "pending", 10, true, "draft"},
		{51, "number", "rejected", 10, true, "draft"},
		{51, "number", "pending", 5, true, "moderation"},
		{50, "", "not_required", 4, true, "draft"},
		{40, "", "not_required", 0, true, "draft"},
		{40, "", "not_required", 10, false, "pending_rights"},
	}
	var channels []string
	for i, p := range profiles {
		id := catalogChannel(t, d, -950-int64(i))
		channels = append(channels, id)
		exec(`UPDATE channel SET subscribers_count=$2, rkn_number=$3, rkn_status=$4, bot_is_admin=$5 WHERE id=$1`, id, p.subs, p.number, p.rkn, p.rights)
		if p.price > 0 {
			setPrice(id, "f_1_24", p.price)
		}
	}
	// The second viable submission can keep its alternative format.
	setPrice(channels[3], "f_2_48", 5)
	// A valid alternative cannot hide an out-of-range offered format.
	setPrice(channels[4], "f_2_48", 5)
	archived := catalogChannel(t, d, -980)
	setPrice(archived, "f_2_48", 10)
	exec(`UPDATE channel SET category_id=(SELECT id FROM channel_category WHERE slug='sport') WHERE id=$1`, archived)
	exec(`UPDATE channel_category SET is_active=false WHERE slug='sport'`)
	if err := db.MigrateURLWithOptions(ctx, d.OwnerURL, dbtest.AppRole, db.MigrateUp, log,
		db.MigrationOptions{ChannelRKNThreshold: 50, ChannelMinPrice: 5}); err != nil {
		t.Fatal(err)
	}
	assertStatus := func(id, want string) {
		t.Helper()
		var status string
		if err := d.Owner.QueryRow(ctx, `SELECT CASE WHEN profile_draft THEN 'draft' ELSE status END FROM channel WHERE id=$1`, id).Scan(&status); err != nil || status != want {
			t.Fatalf("channel %s: status %q, want %q, err %v", id, status, want, err)
		}
	}
	for i, p := range profiles {
		assertStatus(channels[i], p.state)
	}
	assertLegacy := func(id, want string) {
		t.Helper()
		var status string
		var previous *string
		if err := old.QueryRow(ctx, "old_channel", id).Scan(&status, &previous); err != nil || status != want || (previous != nil && *previous == "draft") {
			t.Fatalf("legacy projection %s: %s, previous=%v, err=%v", id, status, previous, err)
		}
	}
	assertLegacy(channels[1], "pending_rights")
	assertLegacy(channels[3], "moderation")
	// After switching back to the old API, a rights refresh implicitly submits.
	// It cannot requeue a partial profile. The old save can submit a valid one.
	if _, err := old.Exec(ctx, `UPDATE channel SET status='moderation' WHERE id=$1`, channels[1]); err != nil {
		t.Fatal(err)
	}
	assertStatus(channels[1], "draft")
	if _, err := old.Exec(ctx, `UPDATE channel SET status='moderation',rkn_number='corrected',rkn_status='pending' WHERE id=$1`, channels[1]); err != nil {
		t.Fatal(err)
	}
	assertLegacy(channels[1], "moderation")
	assertStatus(channels[1], "moderation")
	// New worker disconnects a draft while the old slot still reads it.
	exec(`UPDATE channel SET status='disconnected',status_before_disconnect='draft' WHERE id=$1`, channels[4])
	assertLegacy(channels[4], "disconnected")
	var previous string
	var wasDraft bool
	if err := old.QueryRow(ctx, `SELECT status_before_disconnect,draft_before_disconnect FROM channel WHERE id=$1`, channels[4]).Scan(&previous, &wasDraft); err != nil || previous != "pending_rights" || !wasDraft {
		t.Fatalf("disconnect previous=%s draft=%v err=%v", previous, wasDraft, err)
	}
	assertStatus(archived, "draft")
	exec(`UPDATE placement_format SET is_active=false WHERE id='f_1_24'`)
	assertStatus(channels[0], "draft")
	assertStatus(channels[3], "moderation")
	exec(`UPDATE channel_category SET is_active=false WHERE id=(SELECT category_id FROM channel WHERE id=$1)`, channels[3])
	assertStatus(channels[3], "draft")
}
