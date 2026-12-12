package mongodb

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type ProductRepo struct {
	coll *mongo.Collection
}

func NewProductRepo(db *mongo.Database) *ProductRepo {
	return &ProductRepo{coll: db.Collection("products")}
}

func (r *ProductRepo) List(filter repository.ProductFilter) ([]models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	q := bson.M{}
	if filter.InStockOnly {
		q["inStock"] = true
	}
	if filter.Featured {
		q["featured"] = true
	}

	cat := strings.TrimSpace(filter.Category)
	catLower := strings.ToLower(cat)
	if cat != "" && catLower != "all" && catLower != "all items" && catLower != "all staples" {
		pattern := "^" + regexp.QuoteMeta(cat) + "$"
		q["$or"] = []bson.M{
			{"category": bson.M{"$regex": pattern, "$options": "i"}},
			{"categoryId": bson.M{"$regex": pattern, "$options": "i"}},
		}
	}

	search := strings.TrimSpace(filter.Search)
	if search != "" {
		safe := regexp.QuoteMeta(search)
		searchOr := []bson.M{
			{"nameEn": bson.M{"$regex": safe, "$options": "i"}},
			{"nameTa": bson.M{"$regex": safe, "$options": "i"}},
			{"brand": bson.M{"$regex": safe, "$options": "i"}},
			{"sku": bson.M{"$regex": safe, "$options": "i"}},
			{"category": bson.M{"$regex": safe, "$options": "i"}},
		}
		if existingOr, ok := q["$or"]; ok {
			q = bson.M{"$and": []bson.M{q, {"$or": searchOr}}}
			_ = existingOr
		} else {
			q["$or"] = searchOr
		}
	}

	var sortDoc bson.D
	switch filter.SortBy {
	case "price-asc":
		sortDoc = bson.D{{Key: "sellingPrice", Value: 1}}
	case "price-desc":
		sortDoc = bson.D{{Key: "sellingPrice", Value: -1}}
	case "discount":
		sortDoc = bson.D{{Key: "discountPercent", Value: -1}}
	default:
		sortDoc = bson.D{{Key: "updatedAt", Value: -1}}
	}

	cur, err := r.coll.Find(ctx, q, options.Find().SetSort(sortDoc))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Product, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ProductRepo) FindByID(id string) (models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var p models.Product
	err := r.coll.FindOne(ctx, bson.M{"id": id}).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Product{}, repository.ErrNotFound
	}
	return p, err
}

func (r *ProductRepo) Create(product models.Product) (models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	if product.ID == "" {
		product.ID = newID("prod")
	}
	if product.SKU == "" {
		product.SKU = "KS-" + strings.ToUpper(strings.TrimPrefix(product.ID, "prod-"))
	}
	if product.CreatedAt.IsZero() {
		product.CreatedAt = now
	}
	product.UpdatedAt = now
	product.ApplyPricing()

	if _, err := r.coll.InsertOne(ctx, product); err != nil {
		return models.Product{}, err
	}
	return product, nil
}

func (r *ProductRepo) Update(product models.Product) (models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	existing, err := r.FindByID(product.ID)
	if err != nil {
		return models.Product{}, err
	}
	product.CreatedAt = existing.CreatedAt
	product.UpdatedAt = time.Now().UTC()
	product.ApplyPricing()

	res, err := r.coll.ReplaceOne(ctx, bson.M{"id": product.ID}, product)
	if err != nil {
		return models.Product{}, err
	}
	if res.MatchedCount == 0 {
		return models.Product{}, repository.ErrNotFound
	}
	return product, nil
}

// ReserveStock atomically decrements stockQty only when sufficient inventory exists.
func (r *ProductRepo) ReserveStock(id string, qty int) (models.Product, error) {
	if qty <= 0 {
		return models.Product{}, repository.ErrInvalidAmount
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	var updated models.Product
	err := r.coll.FindOneAndUpdate(
		ctx,
		bson.M{"id": id, "stockQty": bson.M{"$gte": qty}},
		bson.M{
			"$inc": bson.M{"stockQty": -qty},
			"$set": bson.M{"updatedAt": now},
		},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&updated)
	if errors.Is(err, mongo.ErrNoDocuments) {
		if _, findErr := r.FindByID(id); findErr != nil {
			return models.Product{}, findErr
		}
		return models.Product{}, repository.ErrInsufficientStock
	}
	if err != nil {
		return models.Product{}, err
	}
	if updated.StockQty <= 0 && updated.InStock {
		updated.InStock = false
		_, _ = r.coll.UpdateOne(
			ctx,
			bson.M{"id": id, "stockQty": bson.M{"$lte": 0}},
			bson.M{"$set": bson.M{"inStock": false}},
		)
	}
	return updated, nil
}

// ReleaseStock restores previously reserved stockQty (used on order rollback).
func (r *ProductRepo) ReleaseStock(id string, qty int) error {
	if qty <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.coll.UpdateOne(
		ctx,
		bson.M{"id": id},
		bson.M{
			"$inc": bson.M{"stockQty": qty},
			"$set": bson.M{"inStock": true, "updatedAt": time.Now().UTC()},
		},
	)
	return err
}
