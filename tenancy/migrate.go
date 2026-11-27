package tenancy

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
)

// MigrationSet is one goose history: its files and its version table.
type MigrationSet struct {
	FS    fs.FS
	Dir   string // directory inside FS; "" or "." for the root
	Table string // goose version table; "" means goose_db_version
}

func (m MigrationSet) provider(sqlDB *sql.DB) (*goose.Provider, error) {
	fsys := m.FS
	if m.Dir != "" && m.Dir != "." {
		sub, err := fs.Sub(m.FS, m.Dir)
		if err != nil {
			return nil, err
		}
		fsys = sub
	}
	table := m.Table
	if table == "" {
		table = goose.DefaultTablename
	}
	store, err := database.NewStore(goose.DialectPostgres, table)
	if err != nil {
		return nil, err
	}
	return goose.NewProvider("", sqlDB, fsys, goose.WithStore(store))
}

// locked runs fn while holding a session advisory lock: api and worker may
// both migrate on start, and goose takes no lock of its own.
func locked(ctx context.Context, sqlDB *sql.DB, key int64, fn func() error) error {
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrate lock: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		return fmt.Errorf("migrate lock: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", key)
	}()
	return fn()
}

// Migrate applies the pending migrations of each set, in the given order,
// under one advisory lock (lockKey is application-specific).
func Migrate(ctx context.Context, pool *pgxpool.Pool, lockKey int64, sets ...MigrationSet) error {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	return locked(ctx, sqlDB, lockKey, func() error {
		for _, s := range sets {
			p, err := s.provider(sqlDB)
			if err != nil {
				return fmt.Errorf("migrations %s: %w", s.Table, err)
			}
			if _, err := p.Up(ctx); err != nil {
				return fmt.Errorf("migrations %s: %w", s.Table, err)
			}
		}
		return nil
	})
}

// Version returns the current version of one migration set.
func Version(ctx context.Context, pool *pgxpool.Pool, set MigrationSet) (int64, error) {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	p, err := set.provider(sqlDB)
	if err != nil {
		return 0, err
	}
	return p.GetDBVersion(ctx)
}
