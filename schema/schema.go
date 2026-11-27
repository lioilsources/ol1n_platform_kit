// Package schema embeds the kit's goose migrations. Applications run them
// with tenancy.Migrate after their own migrations, under the version table
// VersionTable, so the two histories never collide.
package schema

import (
	"embed"

	"github.com/lioilsources/ol1n_platform_kit/tenancy"
)

// VersionTable is the goose version table of the kit migrations.
const VersionTable = "ol1n_kit_schema_version"

//go:embed migrations/*.sql
var embedded embed.FS

// Migrations returns the migration set of the kit.
func Migrations() tenancy.MigrationSet {
	return tenancy.MigrationSet{FS: embedded, Dir: "migrations", Table: VersionTable}
}
