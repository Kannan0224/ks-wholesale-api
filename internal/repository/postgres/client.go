package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/repository"
)

const (
	queryTimeout   = 8 * time.Second
	connectTimeout = 20 * time.Second
)

// Connect creates a pooled pgx connection pool (compatible with Neon -pooler endpoints),
// verifies connectivity, and ensures tables/indexes exist.
func Connect(databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 10
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := EnsureSchema(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// EnsureSchema executes the idempotent internal SQL DDL statements.
func EnsureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, initSchemaSQL); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, userAddressesSQL); err != nil {
		return err
	}
	if _, err := pool.Exec(ctx, refreshTokensSQL); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, cartItemsSQL)
	return err
}

func newID(prefix string) string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return prefix + "-" + time.Now().Format("150405")
	}
	return prefix + "-" + hex.EncodeToString(b)
}

func nullableStr(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func fromNullStr(s sql.NullString) string {
	if !s.Valid {
		return ""
	}
	return s.String
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func mapErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return repository.ErrNotFound
	}
	return err
}
