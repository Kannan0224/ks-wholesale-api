package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/factory"
	"ks-wholesale-api/internal/router"
)

func main() {
	cfg := config.Load()
	if err := cfg.ValidateForServer(); err != nil {
		log.Fatalf("invalid configuration: %v", err)
	}

	repos, err := factory.NewRepositoryFactory(cfg).Create()
	if err != nil {
		log.Fatalf("failed to initialize repositories (store=%s): %v", cfg.StoreType, err)
	}
	defer func() {
		if repos.Close != nil {
			if closeErr := repos.Close(); closeErr != nil {
				log.Printf("repository close warning: %v", closeErr)
			}
		}
	}()

	engine, drainNotifier := router.NewWithShutdown(cfg, repos)
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MB
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("ks-wholesale-api listening on %s (env=%s, store=%s)", srv.Addr, cfg.Env, cfg.StoreType)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutdown signal received, draining connections...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
	if drainNotifier != nil {
		drainNotifier(shutdownCtx)
	}
	log.Println("ks-wholesale-api stopped cleanly")
}
