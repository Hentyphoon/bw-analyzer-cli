// Package store is the PostgreSQL repository layer and the embedded,
// up-only migrator. pgx types never leave this package.
package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Store is a pool of connections to the bwa database. It is safe for
// concurrent use; every ingest worker shares one Store.
type Store struct {
	pool *pgxpool.Pool
}

// Open connects to the database at url and checks the connection.
// maxConns caps the pool; 0 keeps pgx's default. Ingest passes at least
// its worker count, so no worker ever waits for a connection.
func Open(ctx context.Context, url string, maxConns int32) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parsing database URL: %w", err)
	}
	if maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("creating connection pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases every connection.
func (s *Store) Close() {
	s.pool.Close()
}

// Ping checks that the database is reachable.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// MaxConns reports the pool size.
func (s *Store) MaxConns() int32 {
	return s.pool.Config().MaxConns
}
