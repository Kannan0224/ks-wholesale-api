package mongodb

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type MerchantRepo struct {
	merchants *mongo.Collection
	ledgers   *mongo.Collection
}

func NewMerchantRepo(db *mongo.Database) *MerchantRepo {
	return &MerchantRepo{
		merchants: db.Collection("merchants"),
		ledgers:   db.Collection("merchant_ledgers"),
	}
}

func (r *MerchantRepo) List(filter repository.MerchantFilter) ([]models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	q := bson.M{}
	status := strings.ToLower(strings.TrimSpace(filter.Status))
	if status != "" && status != "all" {
		q["status"] = status
	}
	search := strings.TrimSpace(filter.Search)
	if search != "" {
		safe := regexp.QuoteMeta(search)
		q["$or"] = []bson.M{
			{"businessName": bson.M{"$regex": safe, "$options": "i"}},
			{"ownerName": bson.M{"$regex": safe, "$options": "i"}},
			{"phone": bson.M{"$regex": safe, "$options": "i"}},
			{"city": bson.M{"$regex": safe, "$options": "i"}},
		}
	}

	cur, err := r.merchants.Find(ctx, q, options.Find().SetSort(bson.D{{Key: "updatedAt", Value: -1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.Merchant, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *MerchantRepo) FindByID(id string) (models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var m models.Merchant
	err := r.merchants.FindOne(ctx, bson.M{"id": id}).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Merchant{}, repository.ErrNotFound
	}
	return m, err
}

func (r *MerchantRepo) FindByPhone(phone string) (models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var m models.Merchant
	err := r.merchants.FindOne(ctx, bson.M{"phone": phone}).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return models.Merchant{}, repository.ErrNotFound
	}
	return m, err
}

func (r *MerchantRepo) CreateWithOpeningDebt(merchant models.Merchant, openingDebt float64, note, createdBy string) (models.Merchant, error) {
	if openingDebt < 0 {
		return models.Merchant{}, repository.ErrInvalidAmount
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	if merchant.ID == "" {
		merchant.ID = newID("merch")
	}
	if merchant.Status == "" {
		merchant.Status = models.MerchantActive
	}
	merchant.OutstandingDebt = math.Round(openingDebt*100) / 100
	if merchant.CreatedAt.IsZero() {
		merchant.CreatedAt = now
	}
	merchant.UpdatedAt = now

	if _, err := r.merchants.InsertOne(ctx, merchant); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return models.Merchant{}, repository.ErrAlreadyExists
		}
		return models.Merchant{}, err
	}

	if merchant.OutstandingDebt > 0 {
		if note == "" {
			note = "Opening debt recorded by Admin"
		}
		entry := models.MerchantLedgerEntry{
			ID:           newID("ldg"),
			MerchantID:   merchant.ID,
			Type:         models.LedgerOpening,
			Amount:       merchant.OutstandingDebt,
			BalanceAfter: merchant.OutstandingDebt,
			Note:         note,
			CreatedBy:    createdBy,
			CreatedAt:    now,
		}
		if _, err := r.ledgers.InsertOne(ctx, entry); err != nil {
			return models.Merchant{}, err
		}
	}

	return merchant, nil
}

func (r *MerchantRepo) Update(merchant models.Merchant) (models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	existing, err := r.FindByID(merchant.ID)
	if err != nil {
		return models.Merchant{}, err
	}
	merchant.CreatedAt = existing.CreatedAt
	merchant.UpdatedAt = time.Now().UTC()

	res, err := r.merchants.ReplaceOne(ctx, bson.M{"id": merchant.ID}, merchant)
	if err != nil {
		return models.Merchant{}, err
	}
	if res.MatchedCount == 0 {
		return models.Merchant{}, repository.ErrNotFound
	}
	return merchant, nil
}

func (r *MerchantRepo) ListLedger(merchantID string) ([]models.MerchantLedgerEntry, error) {
	if _, err := r.FindByID(merchantID); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	cur, err := r.ledgers.Find(
		ctx,
		bson.M{"merchantId": merchantID},
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]models.MerchantLedgerEntry, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *MerchantRepo) RecordLedgerEntry(merchantID string, entryType models.LedgerEntryType, amount float64, note, createdBy string) (models.Merchant, models.MerchantLedgerEntry, error) {
	amount = math.Round(amount*100) / 100
	if amount <= 0 {
		return models.Merchant{}, models.MerchantLedgerEntry{}, repository.ErrInvalidAmount
	}

	m, err := r.FindByID(merchantID)
	if err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}

	switch entryType {
	case models.LedgerDebt:
		m.OutstandingDebt = math.Round((m.OutstandingDebt+amount)*100) / 100
	case models.LedgerPayment:
		if amount > m.OutstandingDebt {
			return models.Merchant{}, models.MerchantLedgerEntry{}, repository.ErrExceedsDebt
		}
		m.OutstandingDebt = math.Round((m.OutstandingDebt-amount)*100) / 100
	default:
		return models.Merchant{}, models.MerchantLedgerEntry{}, repository.ErrInvalidAmount
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	m.UpdatedAt = now
	if _, err := r.merchants.UpdateOne(
		ctx,
		bson.M{"id": merchantID},
		bson.M{"$set": bson.M{"outstandingDebt": m.OutstandingDebt, "updatedAt": now}},
	); err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}

	entry := models.MerchantLedgerEntry{
		ID:           newID("ldg"),
		MerchantID:   merchantID,
		Type:         entryType,
		Amount:       amount,
		BalanceAfter: m.OutstandingDebt,
		Note:         note,
		CreatedBy:    createdBy,
		CreatedAt:    now,
	}
	if _, err := r.ledgers.InsertOne(ctx, entry); err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}
	return m, entry, nil
}
