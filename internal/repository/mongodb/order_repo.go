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

type OrderRepo struct {
	coll *mongo.Collection
}

func NewOrderRepo(db *mongo.Database) *OrderRepo {
	return &OrderRepo{coll: db.Collection("orders")}
}

func (r *OrderRepo) List(filter repository.OrderFilter) ([]models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	q := bson.M{}
	if filter.UserID != "" {
		q["userId"] = filter.UserID
	}
	month := strings.TrimSpace(filter.Month)
	if month != "" && month != "all" {
		q["monthKey"] = month
	}
	buyerType := strings.ToLower(strings.TrimSpace(filter.BuyerType))
	if buyerType != "" && buyerType != "all" {
		q["buyerType"] = buyerType
	}
	status := strings.ToLower(strings.TrimSpace(filter.Status))
	if status != "" && status != "all" {
		if status == "active" {
			q["status"] = bson.M{"$nin": []models.OrderStatus{models.OrderDelivered, models.OrderCancelled}}
		} else {
			q["status"] = status
		}
	}
	search := strings.TrimSpace(filter.Search)
	if search != "" {
		safe := regexp.QuoteMeta(search)
		q["$or"] = []bson.M{
			{"orderNo": bson.M{"$regex": safe, "$options": "i"}},
			{"buyerName": bson.M{"$regex": safe, "$options": "i"}},
			{"buyerPhone": bson.M{"$regex": safe, "$options": "i"}},
		}
	}

	cur, err := r.coll.Find(ctx, q, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Order, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *OrderRepo) FindByID(id string) (models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var o models.Order
	err := r.coll.FindOne(ctx, bson.M{"id": id}).Decode(&o)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Order{}, repository.ErrNotFound
	}
	return o, err
}

func (r *OrderRepo) Create(order models.Order) (models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	if order.ID == "" {
		order.ID = newID("ord")
	}
	if order.OrderNo == "" {
		order.OrderNo = "KS-" + now.Format("2006") + "-" + strings.ToUpper(strings.TrimPrefix(order.ID, "ord-"))
	}
	if order.CreatedAt.IsZero() {
		order.CreatedAt = now
	}
	order.UpdatedAt = now
	if order.MonthKey == "" {
		order.MonthKey = order.CreatedAt.Format("2006-01")
	}

	if _, err := r.coll.InsertOne(ctx, order); err != nil {
		return models.Order{}, err
	}
	return order, nil
}

func (r *OrderRepo) UpdateStatus(id string, status models.OrderStatus) (models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	res := r.coll.FindOneAndUpdate(
		ctx,
		bson.M{"id": id},
		bson.M{"$set": bson.M{"status": status, "updatedAt": time.Now().UTC()}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	)
	var updated models.Order
	if err := res.Decode(&updated); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return models.Order{}, repository.ErrNotFound
		}
		return models.Order{}, err
	}
	return updated, nil
}
