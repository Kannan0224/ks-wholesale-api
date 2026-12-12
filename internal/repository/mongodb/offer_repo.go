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

type OfferRepo struct {
	coll *mongo.Collection
}

func NewOfferRepo(db *mongo.Database) *OfferRepo {
	return &OfferRepo{coll: db.Collection("special_offers")}
}

func (r *OfferRepo) List(filter repository.OfferFilter) ([]models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	q := bson.M{}
	scope := strings.TrimSpace(filter.Scope)
	if scope != "" && scope != "all" {
		q["scope"] = scope
	}
	if pid := strings.TrimSpace(filter.ProductID); pid != "" {
		q["productId"] = pid
	}
	if tid := strings.TrimSpace(filter.TargetID); tid != "" {
		q["targetId"] = tid
	}
	if filter.ActiveOnly {
		q["active"] = true
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		safe := regexp.QuoteMeta(search)
		q["$or"] = []bson.M{
			{"productName": bson.M{"$regex": safe, "$options": "i"}},
			{"targetLabel": bson.M{"$regex": safe, "$options": "i"}},
			{"labelText": bson.M{"$regex": safe, "$options": "i"}},
		}
	}

	cur, err := r.coll.Find(ctx, q, options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.SpecialOffer, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *OfferRepo) FindByID(id string) (models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var o models.SpecialOffer
	err := r.coll.FindOne(ctx, bson.M{"id": id}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.SpecialOffer{}, repository.ErrNotFound
	}
	return o, err
}

func (r *OfferRepo) Upsert(offer models.SpecialOffer) (models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	var existing models.SpecialOffer
	err := r.coll.FindOne(ctx, bson.M{
		"productId": offer.ProductID,
		"scope":     offer.Scope,
		"targetId":  offer.TargetID,
	}).Decode(&existing)
	if err == nil {
		offer.ID = existing.ID
		offer.CreatedAt = existing.CreatedAt
		offer.UpdatedAt = now
		if _, repErr := r.coll.ReplaceOne(ctx, bson.M{"id": existing.ID}, offer); repErr != nil {
			return models.SpecialOffer{}, repErr
		}
		return offer, nil
	}
	if !errors.Is(err, mongo.ErrNoDocuments) {
		return models.SpecialOffer{}, err
	}

	if offer.ID == "" {
		offer.ID = newID("ofr")
	}
	if offer.CreatedAt.IsZero() {
		offer.CreatedAt = now
	}
	offer.UpdatedAt = now

	if _, err := r.coll.InsertOne(ctx, offer); err != nil {
		return models.SpecialOffer{}, err
	}
	return offer, nil
}

func (r *OfferRepo) Update(offer models.SpecialOffer) (models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	existing, err := r.FindByID(offer.ID)
	if err != nil {
		return models.SpecialOffer{}, err
	}
	offer.CreatedAt = existing.CreatedAt
	offer.UpdatedAt = time.Now().UTC()

	res, err := r.coll.ReplaceOne(ctx, bson.M{"id": offer.ID}, offer)
	if err != nil {
		return models.SpecialOffer{}, err
	}
	if res.MatchedCount == 0 {
		return models.SpecialOffer{}, repository.ErrNotFound
	}
	return offer, nil
}

func (r *OfferRepo) Delete(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	res, err := r.coll.DeleteOne(ctx, bson.M{"id": id})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		return repository.ErrNotFound
	}
	return nil
}
