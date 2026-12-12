package mongodb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const (
	queryTimeout   = 5 * time.Second
	connectTimeout = 20 * time.Second
)

// Connect opens a MongoDB connection pool, verifies connectivity, and ensures indexes.
func Connect(uri, dbName string) (*mongo.Client, *mongo.Database, error) {
	clientOpts := options.Client().
		ApplyURI(uri).
		SetConnectTimeout(10 * time.Second).
		SetServerSelectionTimeout(15 * time.Second)

	client, err := mongo.Connect(clientOpts)
	if err != nil {
		return nil, nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()

	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		if strings.Contains(err.Error(), "tls: internal error") {
			return nil, nil, fmt.Errorf("%w (hint: verify MongoDB Atlas Network Access -> IP Access List allows this host's outbound IP, or 0.0.0.0/0 for cloud containers with dynamic IPs)", err)
		}
		return nil, nil, err
	}

	db := client.Database(dbName)
	if err := ensureIndexes(ctx, db); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, nil, err
	}

	return client, db, nil
}

func ensureIndexes(ctx context.Context, db *mongo.Database) error {
	indexes := []struct {
		coll  string
		model mongo.IndexModel
	}{
		{
			coll: "categories",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "slug", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "users",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "phone", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "otps",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "phone", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "otps",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "expiresAt", Value: 1}},
				Options: options.Index().SetExpireAfterSeconds(0),
			},
		},
		{
			coll: "products",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "id", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "products",
			model: mongo.IndexModel{
				Keys: bson.D{{Key: "categoryId", Value: 1}},
			},
		},
		{
			coll: "orders",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "id", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "orders",
			model: mongo.IndexModel{
				Keys: bson.D{{Key: "monthKey", Value: 1}, {Key: "buyerType", Value: 1}},
			},
		},
		{
			coll: "merchants",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "id", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "merchants",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "phone", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "merchant_ledgers",
			model: mongo.IndexModel{
				Keys: bson.D{{Key: "merchantId", Value: 1}},
			},
		},
		{
			coll: "special_offers",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "id", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "special_offers",
			model: mongo.IndexModel{
				Keys:    bson.D{{Key: "productId", Value: 1}, {Key: "scope", Value: 1}, {Key: "targetId", Value: 1}},
				Options: options.Index().SetUnique(true),
			},
		},
		{
			coll: "special_offers",
			model: mongo.IndexModel{
				Keys: bson.D{{Key: "active", Value: 1}},
			},
		},
	}

	for _, idx := range indexes {
		if _, err := db.Collection(idx.coll).Indexes().CreateOne(ctx, idx.model); err != nil {
			return err
		}
	}
	return nil
}

func newID(prefix string) string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return prefix + "-" + time.Now().Format("150405")
	}
	return prefix + "-" + hex.EncodeToString(b)
}
