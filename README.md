# ol1n_platform_kit

Sdílený Go kód TerraReality a MegaJob.

Obsahuje:
- pracovní prostory s row-level security;
- auditní záznam;
- feature flagy.

Další balíčky přibudou (viz `docs/ADR/0001-k1-platform-cut.md`).

## Použití

```go
import (
	"github.com/lioilsources/ol1n_platform_kit/audit"
	"github.com/lioilsources/ol1n_platform_kit/schema"
	"github.com/lioilsources/ol1n_platform_kit/tenancy"
)

// Nejdřív migrace aplikace (splní smlouvu), pak migrace knihovny.
err := tenancy.Migrate(ctx, pool, lockKey,
	tenancy.MigrationSet{FS: appMigrations, Table: "goose_db_version"},
	schema.Migrations())

t := tenancy.Tenancy{Role: "megajob_app"}
err = t.AsUser(ctx, pool, userID, func(tx pgx.Tx) error {
	// ... změna pod RLS ...
	return audit.Record(ctx, tx, audit.Event{Entity: "shift", Action: "shift.accept"})
})
```

Co musí aplikace poskytnout (smlouva): tabulky `users(id)` a `organizations(id)` a funkce `uuid_v7()`, `app_current_user()` a `app_user_org_ids()`. Ukázka je v `sqlc/contract.sql`.

## Vývoj

```
make gen gen-check lint test
TEST_DATABASE_URL=postgres://… make test   # včetně integračních testů
```
