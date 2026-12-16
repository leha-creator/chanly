package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/leha-creator/chanly/internal/platform/db"
	"github.com/leha-creator/chanly/internal/platform/dbtest"
	"github.com/leha-creator/chanly/internal/platform/ids"
	"github.com/leha-creator/chanly/internal/platform/logx"
	"github.com/leha-creator/chanly/migrations"
)

func TestORDUpgradeFrom119Without117(t *testing.T) {
	d := dbtest.New(t)
	ctx := context.Background()
	migrate := func(command string) {
		t.Helper()
		if err := db.MigrateURL(ctx, d.OwnerURL, dbtest.AppRole, command, logx.Discard()); err != nil {
			t.Fatal(err)
		}
	}
	owner := stdlib.OpenDBFromPool(d.Owner)
	defer owner.Close()
	p, err := goose.NewProvider(goose.DialectPostgres, owner, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	for {
		v, err := p.GetDBVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v == 119 {
			break
		}
		if v < 119 {
			t.Fatal(v)
		}
		migrate(db.MigrateDown)
	}
	if _, err = p.ApplyVersion(ctx, 117, false); err != nil {
		t.Fatal(err)
	}

	// The compatibility release keeps writing while the schema changes.
	org, _, _, _, _, _, _ := orderFixture(t, d)
	insert := func(want int64) {
		t.Helper()
		tag, err := d.Pool.Exec(ctx, `INSERT INTO ord_organization(id,organization_id,is_rr,sync_status,created_at,updated_at)
 VALUES($1,$2,false,'pending',now(),now()) ON CONFLICT ON CONSTRAINT ord_organization_organization_id_key DO NOTHING`, ids.New(), org)
		if err != nil || tag.RowsAffected() != want {
			t.Fatal(tag, err)
		}
	}
	insert(1)
	migrate(db.MigrateUp)
	insert(0)
	migrate(db.MigrateUp)
	var provider string
	if err = d.Pool.QueryRow(ctx, "SELECT provider FROM ord_organization WHERE organization_id=$1", org).Scan(&provider); err != nil || provider != "yandex_ord" {
		t.Fatal(provider, err)
	}
	var count int
	if err = d.Owner.QueryRow(ctx, "SELECT count(*) FROM goose_db_version WHERE is_applied AND version_id IN (117,118,119,120,121)").Scan(&count); err != nil || count != 5 {
		t.Fatal(count, err)
	}
}
