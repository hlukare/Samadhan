// Package db owns the Postgres pool for every Go service.
//
// We use pgx directly (not database/sql) for typed scans and connection-level
// features. Query SQL stays in caller files for now; future commits add
// sqlc-generated typed queries.
package db

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"samadhan/backend/internal/enc"
)

const defaultDialTimeout = 5 * time.Second

// NewPool reads POSTGRES_DSN from the environment, opens a pool, and verifies
// connectivity with a single Ping. Fails closed if either step fails.
func NewPool(ctx context.Context) (*pgxpool.Pool, error) {
	dsn := os.Getenv("POSTGRES_DSN")
	if dsn == "" {
		return nil, fmt.Errorf("POSTGRES_DSN env var is required")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse DSN: %w", err)
	}
	cfg.ConnConfig.ConnectTimeout = defaultDialTimeout

	// Load the pgcrypto symmetric key into the app.enc_key session GUC on every
	// connection, so encrypted columns (identities.value, mock_transactions
	// beneficiary fields) can be read/written via current_setting('app.enc_key').
	enc.InstallKey(cfg)

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pgxpool new: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, defaultDialTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return pool, nil
}
