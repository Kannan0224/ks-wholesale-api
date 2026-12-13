package main

import (
	"context"
	"flag"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/repository/postgres"
)

func main() {
	flag.Parse()

	cfg := config.Load()
	directURL := cfg.DatabaseDirectURL
	if directURL == "" {
		directURL = cfg.DatabaseURL
	}
	if directURL == "" {
		log.Fatal("DATABASE_URL_UNPOOLED or DATABASE_URL must be set to run migrations")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, directURL)
	if err != nil {
		log.Fatalf("connect postgres failed: %v", err)
	}
	defer pool.Close()

	if err := pool.Ping(ctx); err != nil {
		log.Fatalf("ping postgres failed: %v", err)
	}

	if err := postgres.EnsureSchema(ctx, pool); err != nil {
		log.Fatalf("apply schema failed: %v", err)
	}
	log.Println("Applied Postgres schema migrations cleanly via direct connection.")
}
