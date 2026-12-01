// Package postgres implements PostgreSQL 17 persistence stores and embeds
// forward-only goose/v3 SQL migrations on top of L0 internal/infra/db.
package postgres

import (
	"context"
	"embed"

	"github.com/Karlsk/synapse-os/internal/infra/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MigrationsFS embeds all versioned SQL migrations under migrations/*.sql.
//
//go:embed migrations/*.sql
var MigrationsFS embed.FS

// Migrate applies all pending embedded PostgreSQL migrations via L0 internal/infra/db.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := db.MigrateUp(ctx, pool, MigrationsFS, "migrations")
	return err
}

// MigrateDown reverts all applied embedded PostgreSQL migrations back to version 0.
func MigrateDown(ctx context.Context, pool *pgxpool.Pool) error {
	for {
		v, err := db.MigrateVersion(ctx, pool, MigrationsFS, "migrations")
		if err != nil {
			return err
		}
		if v == 0 {
			return nil
		}
		res, err := db.MigrateDownOne(ctx, pool, MigrationsFS, "migrations")
		if err != nil {
			return err
		}
		if res == nil {
			return nil
		}
	}
}

// MigrateDownOne reverts the most recently applied embedded migration via L0 internal/infra/db.
func MigrateDownOne(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := db.MigrateDownOne(ctx, pool, MigrationsFS, "migrations")
	return err
}
