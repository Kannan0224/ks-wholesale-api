package repository

import (
	"errors"
	"strings"
	"time"

	"ks-wholesale-api/internal/models"
)

var (
	ErrNotFound          = errors.New("record not found")
	ErrAlreadyExists     = errors.New("record already exists")
	ErrInvalidAmount     = errors.New("amount must be greater than zero")
	ErrExceedsDebt       = errors.New("payment amount exceeds current outstanding debt")
	ErrInsufficientStock = errors.New("insufficient product stock")
)

type ProductFilter struct {
	Category    string
	Search      string
	InStockOnly bool
	Featured    bool
	SortBy      string // popular | price-asc | price-desc | discount
}

type OrderFilter struct {
	Month     string // YYYY-MM (empty = all months)
	BuyerType string // all | user | merchant
	Status    string // all | placed | confirmed | packed | dispatched | delivered | cancelled
	Search    string
	UserID    string
}

type MerchantFilter struct {
	Search string
	Status string // all | active | suspended
}

type OfferFilter struct {
	Scope      string // all | global_user | global_merchant | specific_merchant | specific_user
	ProductID  string
	TargetID   string
	ActiveOnly bool
	Search     string
}

type OTPRecord struct {
	Phone     string
	Code      string
	ExpiresAt time.Time
	Attempts  int
}

type RefreshTokenRecord struct {
	ID         string
	UserID     string
	FamilyID   string
	TokenHash  string
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	ReplacedBy string
	CreatedAt  time.Time
}

type RefreshTokenRepository interface {
	Create(rec RefreshTokenRecord) error
	FindByTokenHash(tokenHash string) (RefreshTokenRecord, error)
	Rotate(oldID string, replacement RefreshTokenRecord) error
	RevokeFamily(familyID string) error
	RevokeAllForUser(userID string) error
}

type CategoryRepository interface {
	List() ([]models.Category, error)
	Upsert(category models.Category) error
}

type UserRepository interface {
	List(search string) ([]models.User, error)
	FindByID(id string) (models.User, error)
	FindByPhone(phone string) (models.User, error)
	FindByEmail(email string) (models.User, error)
	Create(user models.User) (models.User, error)
	Update(user models.User) (models.User, error)
	UpdatePassword(userID, passwordHash string) error
	SaveOTP(phone, code string, expiresAt time.Time) error
	GetOTP(phone string) (OTPRecord, error)
	ClaimOTPAttempt(phone string, maxAttempts int) (OTPRecord, error)
	DeleteOTP(phone string) error
}

type ProductRepository interface {
	List(filter ProductFilter) ([]models.Product, error)
	FindByID(id string) (models.Product, error)
	Create(product models.Product) (models.Product, error)
	Update(product models.Product) (models.Product, error)
	Delete(id string) error
	ReserveStock(id string, qty int) (models.Product, error)
	ReleaseStock(id string, qty int) error
	ReserveVariantStock(id, variantID string, qty int) (models.Product, error)
	ReleaseVariantStock(id, variantID string, qty int) error
}

type OrderRepository interface {
	List(filter OrderFilter) ([]models.Order, error)
	FindByID(id string) (models.Order, error)
	Create(order models.Order) (models.Order, error)
	UpdateStatus(id string, status models.OrderStatus) (models.Order, error)
}

type MerchantRepository interface {
	List(filter MerchantFilter) ([]models.Merchant, error)
	FindByID(id string) (models.Merchant, error)
	FindByPhone(phone string) (models.Merchant, error)
	CreateWithOpeningDebt(merchant models.Merchant, openingDebt float64, note, createdBy string) (models.Merchant, error)
	Update(merchant models.Merchant) (models.Merchant, error)
	ListLedger(merchantID string) ([]models.MerchantLedgerEntry, error)
	RecordLedgerEntry(merchantID string, entryType models.LedgerEntryType, amount float64, note, createdBy string) (models.Merchant, models.MerchantLedgerEntry, error)
}

type OfferRepository interface {
	List(filter OfferFilter) ([]models.SpecialOffer, error)
	FindByID(id string) (models.SpecialOffer, error)
	Upsert(offer models.SpecialOffer) (models.SpecialOffer, error)
	Update(offer models.SpecialOffer) (models.SpecialOffer, error)
	Delete(id string) error
}

type AddressRepository interface {
	ListByUser(userID string) ([]models.UserAddress, error)
	FindByID(id, userID string) (models.UserAddress, error)
	Create(addr models.UserAddress) (models.UserAddress, error)
	Update(addr models.UserAddress) (models.UserAddress, error)
	SetDefault(id, userID string) (models.UserAddress, error)
	Delete(id, userID string) error
}

type CartRepository interface {
	ListByUser(userID string) ([]models.CartItemRecord, error)
	UpsertItem(userID, productID, variantID string, qty int) error
	AddOrIncrement(userID, productID, variantID string, delta int, maxStock int) error
	MergeItems(userID string, items []models.CartItemRecord, replace bool, maxStockByKey map[string]int) error
	RemoveItem(userID, productID, variantID string) error
	Clear(userID string) error
}

// CartLineKey builds a stable composite key for cart items across store and handlers.
func CartLineKey(productID, variantID string) string {
	return strings.TrimSpace(productID) + "|" + strings.TrimSpace(variantID)
}

// Repositories groups domain repositories constructed by RepositoryFactory.
type Repositories struct {
	Categories    CategoryRepository
	Users         UserRepository
	RefreshTokens RefreshTokenRepository
	Addresses     AddressRepository
	Carts         CartRepository
	Products      ProductRepository
	Orders        OrderRepository
	Merchants     MerchantRepository
	Offers        OfferRepository
	HealthCheck   func() error
	Close         func() error
}
