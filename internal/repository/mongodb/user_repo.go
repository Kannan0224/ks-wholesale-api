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

type UserRepo struct {
	users *mongo.Collection
	otps  *mongo.Collection
}

func NewUserRepo(db *mongo.Database) *UserRepo {
	return &UserRepo{
		users: db.Collection("users"),
		otps:  db.Collection("otps"),
	}
}

func (r *UserRepo) List(search string) ([]models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	q := bson.M{"role": bson.M{"$ne": models.RoleAdmin}}
	if s := strings.TrimSpace(search); s != "" {
		safe := regexp.QuoteMeta(s)
		q["$or"] = []bson.M{
			{"name": bson.M{"$regex": safe, "$options": "i"}},
			{"phone": bson.M{"$regex": safe, "$options": "i"}},
			{"city": bson.M{"$regex": safe, "$options": "i"}},
		}
	}

	cur, err := r.users.Find(ctx, q, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(100))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.User, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *UserRepo) FindByID(id string) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var u models.User
	err := r.users.FindOne(ctx, bson.M{"id": id}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.User{}, repository.ErrNotFound
	}
	return u, err
}

func (r *UserRepo) FindByPhone(phone string) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var u models.User
	err := r.users.FindOne(ctx, bson.M{"phone": phone}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.User{}, repository.ErrNotFound
	}
	return u, err
}

func (r *UserRepo) Create(user models.User) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	if user.ID == "" {
		user.ID = newID("usr")
	}
	if user.CreatedAt.IsZero() {
		user.CreatedAt = time.Now().UTC()
	}
	_, err := r.users.InsertOne(ctx, user)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return models.User{}, repository.ErrAlreadyExists
		}
		return models.User{}, err
	}
	return user, nil
}

func (r *UserRepo) Update(user models.User) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	res, err := r.users.ReplaceOne(ctx, bson.M{"id": user.ID}, user)
	if err != nil {
		return models.User{}, err
	}
	if res.MatchedCount == 0 {
		return models.User{}, repository.ErrNotFound
	}
	return user, nil
}

func (r *UserRepo) SaveOTP(phone, code string, expiresAt time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rec := repository.OTPRecord{
		Phone:     phone,
		Code:      code,
		ExpiresAt: expiresAt,
		Attempts:  0,
	}
	_, err := r.otps.ReplaceOne(ctx, bson.M{"phone": phone}, rec, options.Replace().SetUpsert(true))
	return err
}

func (r *UserRepo) GetOTP(phone string) (repository.OTPRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var rec repository.OTPRecord
	err := r.otps.FindOne(ctx, bson.M{"phone": phone}).Decode(&rec)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return repository.OTPRecord{}, repository.ErrNotFound
	}
	return rec, err
}

func (r *UserRepo) ClaimOTPAttempt(phone string, maxAttempts int) (repository.OTPRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	var rec repository.OTPRecord
	err := r.otps.FindOneAndUpdate(
		ctx,
		bson.M{
			"phone":     phone,
			"attempts":  bson.M{"$lt": maxAttempts},
			"expiresAt": bson.M{"$gt": now},
		},
		bson.M{"$inc": bson.M{"attempts": 1}},
		options.FindOneAndUpdate().SetReturnDocument(options.After),
	).Decode(&rec)
	if errors.Is(err, mongo.ErrNoDocuments) {
		_, _ = r.otps.DeleteOne(ctx, bson.M{"phone": phone})
		return repository.OTPRecord{}, repository.ErrNotFound
	}
	return rec, err
}

func (r *UserRepo) DeleteOTP(phone string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.otps.DeleteOne(ctx, bson.M{"phone": phone})
	return err
}
