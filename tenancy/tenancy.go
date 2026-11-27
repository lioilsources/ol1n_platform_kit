// Package tenancy owns the PostgreSQL pool, transactions and row-level
// security per user: AsUser switches to the application's RLS role and sets
// the current user, so tables guarded by app_user_org_ids() only expose rows
// of the user's organizations (TerraReality ADR 0004).
package tenancy

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultUserSetting is the session setting read by app_current_user().
const DefaultUserSetting = "app.current_user"

// Tenancy holds the application's RLS names.
type Tenancy struct {
	// Role is the restricted role RLS applies to (e.g. "terra_app").
	Role string
	// UserSetting is the setting app_current_user() reads; empty means
	// DefaultUserSetting.
	UserSetting string
}

func (t Tenancy) setting() string {
	if t.UserSetting == "" {
		return DefaultUserSetting
	}
	return t.UserSetting
}

// Open creates a pgx pool and verifies connectivity. Each option may adjust
// the pool config before the pool is created (e.g. AfterConnect hooks).
func Open(ctx context.Context, url string, opts ...func(*pgxpool.Config)) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if cfg.MaxConns < 16 {
		cfg.MaxConns = 16
	}
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 10 * time.Minute
	for _, o := range opts {
		o(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// InTx runs fn in a transaction as the login role (system context: auth,
// jobs, backoffice). Authorization is the caller's responsibility.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, fn)
}

// AsUser runs fn in a transaction with row-level security enforced for userID.
func (t Tenancy) AsUser(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+pgx.Identifier{t.Role}.Sanitize()); err != nil {
			return fmt.Errorf("set role: %w", err)
		}
		if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", t.setting(), userID.String()); err != nil {
			return fmt.Errorf("set current user: %w", err)
		}
		return fn(tx)
	})
}

// Elevate ends row-level security for the rest of an AsUser transaction: the
// role returns to the login role and the current user is cleared. Callers
// first check access under RLS, then do the system part of the same change.
func (t Tenancy) Elevate(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "RESET ROLE"); err != nil {
		return fmt.Errorf("reset role: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT set_config($1, '', true)", t.setting()); err != nil {
		return fmt.Errorf("clear current user: %w", err)
	}
	return nil
}
