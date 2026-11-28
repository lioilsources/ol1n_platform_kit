package kittest

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/lioilsources/ol1n_platform_kit/audit"
	"github.com/lioilsources/ol1n_platform_kit/flags"
	"github.com/lioilsources/ol1n_platform_kit/principal"
	"github.com/lioilsources/ol1n_platform_kit/ruian"
	"github.com/lioilsources/ol1n_platform_kit/schema"
	"github.com/lioilsources/ol1n_platform_kit/tenancy"
)

const lockKey = 0x6b69745f74657374 // "kit_test"

func TestMigrateIsIdempotentAndRecords(t *testing.T) {
	pool, _ := Pool(t)
	ctx := context.Background()
	for range 2 {
		if err := tenancy.Migrate(ctx, pool, lockKey, schema.Migrations()); err != nil {
			t.Fatal(err)
		}
	}
	v, err := tenancy.Version(ctx, pool, schema.Migrations())
	if err != nil || v != 4 {
		t.Fatalf("version = %d, %v", v, err)
	}

	var user uuid.UUID
	if err := pool.QueryRow(ctx, "INSERT INTO users DEFAULT VALUES RETURNING id").Scan(&user); err != nil {
		t.Fatal(err)
	}
	actx := principal.With(ctx, principal.Principal{UserID: user})
	if err := tenancy.InTx(ctx, pool, func(tx pgx.Tx) error {
		return audit.Record(actx, tx, audit.Event{Entity: "site", Action: "site.create"})
	}); err != nil {
		t.Fatal(err)
	}

	fs := flags.New(pool, map[string]bool{"presence.strict": false}, nil)
	if _, err := fs.Set(ctx, user, "presence.strict", true, nil); err != nil {
		t.Fatal(err)
	}
	if !fs.Enabled(ctx, "presence.strict") {
		t.Fatal("flag not stored")
	}
	if _, err := fs.Set(ctx, user, "nope", true, nil); err != flags.ErrUnknown {
		t.Fatalf("unknown key: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE actor_id = $1", user).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit rows = %d, %v", n, err)
	}
}

// An application whose own history already created the tables (TerraReality)
// applies the kit migrations as a no-op and keeps its data.
func TestMigrateOverExistingTables(t *testing.T) {
	pool, _ := Pool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
CREATE TABLE audit_events (id uuid PRIMARY KEY DEFAULT uuid_v7(), occurred_at timestamptz NOT NULL DEFAULT now(),
  actor_id uuid REFERENCES users(id), impersonator_id uuid REFERENCES users(id), org_id uuid REFERENCES organizations(id),
  entity text NOT NULL, entity_id uuid, action text NOT NULL, diff jsonb NOT NULL DEFAULT '{}'::jsonb, ip inet, request_id text);
ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;
CREATE POLICY audit_events_member ON audit_events
  USING (org_id IN (SELECT app_user_org_ids()) OR actor_id = app_current_user());
INSERT INTO audit_events (entity, action) VALUES ('old', 'old.kept');`); err != nil {
		t.Fatal(err)
	}
	if err := tenancy.Migrate(ctx, pool, lockKey, schema.Migrations()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'old.kept'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("existing rows = %d, %v", n, err)
	}
}

// The embedded RÚIAN sample imports and is searchable by address.
func TestRuianSampleImportAndSearch(t *testing.T) {
	pool, _ := Pool(t)
	ctx := context.Background()
	if err := tenancy.Migrate(ctx, pool, lockKey, schema.Migrations()); err != nil {
		t.Fatal(err)
	}
	n, err := ruian.SeedSample(ctx, pool)
	if err != nil || n == 0 {
		t.Fatalf("seed = %d, %v", n, err)
	}
	if again, err := ruian.SeedSample(ctx, pool); err != nil || again != 0 {
		t.Fatalf("second seed = %d, %v", again, err)
	}
	var label string
	var lat float64
	if err := pool.QueryRow(ctx, `SELECT label, ST_Y(location::geometry) FROM ruian_places ORDER BY id LIMIT 1`).
		Scan(&label, &lat); err != nil {
		t.Fatal(err)
	}
	if label == "" || lat < 48 || lat > 51.5 {
		t.Fatalf("place %q at lat %f is not in Czechia", label, lat)
	}
}
