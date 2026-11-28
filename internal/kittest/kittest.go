// Package kittest gives integration tests an isolated schema with the
// application contract. Tests are skipped without TEST_DATABASE_URL.
package kittest

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lioilsources/ol1n_platform_kit/tenancy"
)

// Contract creates the objects every application provides (docs/ADR/0001).
const Contract = `
CREATE TABLE users (id uuid PRIMARY KEY DEFAULT gen_random_uuid());
CREATE TABLE organizations (id uuid PRIMARY KEY DEFAULT gen_random_uuid());
CREATE TABLE memberships (org_id uuid REFERENCES organizations(id), user_id uuid REFERENCES users(id));
CREATE FUNCTION uuid_v7() RETURNS uuid LANGUAGE sql AS $$ SELECT gen_random_uuid() $$;
CREATE FUNCTION app_current_user() RETURNS uuid LANGUAGE sql STABLE AS
  $$ SELECT nullif(current_setting('app.current_user', true), '')::uuid $$;
CREATE FUNCTION app_user_org_ids() RETURNS SETOF uuid LANGUAGE sql STABLE SECURITY DEFINER AS
  $$ SELECT org_id FROM memberships WHERE user_id = app_current_user() $$;
`

// Pool returns a pool whose search_path is a fresh schema holding the
// contract, and the schema name. The schema is dropped after the test.
func Pool(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("kit_test_%d", rand.Uint64()%1e12)
	admin, err := tenancy.Open(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema+",public") // public: extensions of the image (PostGIS)
	u.RawQuery = q.Encode()
	pool, err := tenancy.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, Contract); err != nil {
		t.Fatal(err)
	}
	return pool, schema
}
