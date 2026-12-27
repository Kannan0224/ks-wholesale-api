package factory

import (
	"context"
	"fmt"
	"time"

	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/repository"
	"ks-wholesale-api/internal/repository/postgres"
	"ks-wholesale-api/internal/repository/store"
)

// RepositoryFactory creates concrete repository implementations based on configuration.
type RepositoryFactory struct {
	cfg config.Config
}

func NewRepositoryFactory(cfg config.Config) *RepositoryFactory {
	return &RepositoryFactory{cfg: cfg}
}

func (f *RepositoryFactory) Create() (repository.Repositories, error) {
	switch f.cfg.StoreType {
	case "postgres", "neon", "":
		connURL := f.cfg.DatabaseURL
		if connURL == "" {
			connURL = f.cfg.DatabaseDirectURL
		}
		if connURL == "" {
			return repository.Repositories{}, fmt.Errorf("DATABASE_URL must be configured when store=%s", f.cfg.StoreType)
		}
		pool, err := postgres.Connect(connURL)
		if err != nil {
			return repository.Repositories{}, err
		}
		return repository.Repositories{
			Categories:    postgres.NewCategoryRepo(pool),
			Users:         postgres.NewUserRepo(pool),
			RefreshTokens: postgres.NewRefreshTokenRepo(pool),
			Addresses:     postgres.NewAddressRepo(pool),
			Carts:         postgres.NewCartRepo(pool),
			Products:   postgres.NewProductRepo(pool),
			Orders:     postgres.NewOrderRepo(pool),
			Merchants:  postgres.NewMerchantRepo(pool),
			Offers:     postgres.NewOfferRepo(pool),
			HealthCheck: func() error {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				return pool.Ping(ctx)
			},
			Close: func() error {
				pool.Close()
				return nil
			},
		}, nil

	case "memory":
		ds, err := store.NewDataStore("")
		if err != nil {
			return repository.Repositories{}, err
		}
		return repository.Repositories{
			Categories:    store.NewCategoryRepo(ds),
			Users:         store.NewUserRepo(ds),
			RefreshTokens: store.NewRefreshTokenRepo(ds),
			Addresses:     store.NewAddressRepo(ds),
			Carts:         store.NewCartRepo(ds),
			Products:    store.NewProductRepo(ds),
			Orders:      store.NewOrderRepo(ds),
			Merchants:   store.NewMerchantRepo(ds),
			Offers:      store.NewOfferRepo(ds),
			HealthCheck: func() error { return nil },
			Close:       func() error { return nil },
		}, nil

	case "file":
		ds, err := store.NewDataStore(f.cfg.StoreFile)
		if err != nil {
			return repository.Repositories{}, err
		}
		return repository.Repositories{
			Categories:    store.NewCategoryRepo(ds),
			Users:         store.NewUserRepo(ds),
			RefreshTokens: store.NewRefreshTokenRepo(ds),
			Addresses:     store.NewAddressRepo(ds),
			Carts:         store.NewCartRepo(ds),
			Products:    store.NewProductRepo(ds),
			Orders:      store.NewOrderRepo(ds),
			Merchants:   store.NewMerchantRepo(ds),
			Offers:      store.NewOfferRepo(ds),
			HealthCheck: func() error { return nil },
			Close:       func() error { return nil },
		}, nil

	default:
		return repository.Repositories{}, fmt.Errorf("unsupported store type: %s", f.cfg.StoreType)
	}
}
