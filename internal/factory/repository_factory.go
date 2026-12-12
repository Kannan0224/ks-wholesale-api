package factory

import (
	"context"
	"fmt"
	"time"

	"ks-wholesale-api/internal/config"
	"ks-wholesale-api/internal/repository"
	"ks-wholesale-api/internal/repository/mongodb"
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
	case "mongodb", "":
		client, db, err := mongodb.Connect(f.cfg.MongoURI, f.cfg.MongoDB)
		if err != nil {
			return repository.Repositories{}, err
		}
		return repository.Repositories{
			Categories: mongodb.NewCategoryRepo(db),
			Users:      mongodb.NewUserRepo(db),
			Products:   mongodb.NewProductRepo(db),
			Orders:     mongodb.NewOrderRepo(db),
			Merchants:  mongodb.NewMerchantRepo(db),
			Offers:     mongodb.NewOfferRepo(db),
			HealthCheck: func() error {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				return client.Ping(ctx, nil)
			},
			Close: func() error {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				return client.Disconnect(ctx)
			},
		}, nil

	case "memory":
		ds, err := store.NewDataStore("")
		if err != nil {
			return repository.Repositories{}, err
		}
		return repository.Repositories{
			Categories:  store.NewCategoryRepo(ds),
			Users:       store.NewUserRepo(ds),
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
			Categories:  store.NewCategoryRepo(ds),
			Users:       store.NewUserRepo(ds),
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
