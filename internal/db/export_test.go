package db

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MigrateTo applies the migrations up to version, for tests of a migration's
// data changes.
func MigrateTo(ctx context.Context, pool *pgxpool.Pool, version int64) error {
	_, err := migrate(ctx, pool, version)
	return err
}
