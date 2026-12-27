package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type snapshot struct {
	Categories []models.Category            `json:"categories"`
	Users      []models.User                `json:"users"`
	Addresses  []models.UserAddress         `json:"addresses"`
	Products   []models.Product             `json:"products"`
	Orders     []models.Order               `json:"orders"`
	Merchants  []models.Merchant            `json:"merchants"`
	Ledgers       []models.MerchantLedgerEntry    `json:"ledgers"`
	Offers        []models.SpecialOffer           `json:"offers"`
	CartItems     []models.CartItemRecord         `json:"cartItems,omitempty"`
	RefreshTokens []repository.RefreshTokenRecord `json:"refreshTokens,omitempty"`
}

// DataStore holds synchronized in-memory/file state for unit tests (zero hardcoded domain items).
type DataStore struct {
	mu       sync.RWMutex
	filePath string

	categories    []models.Category
	users         []models.User
	addresses     []models.UserAddress
	products      []models.Product
	orders        []models.Order
	merchants     []models.Merchant
	ledgers       []models.MerchantLedgerEntry
	offers        []models.SpecialOffer
	cartItems     []models.CartItemRecord
	otps          map[string]repository.OTPRecord
	refreshTokens []repository.RefreshTokenRecord
}

func NewDataStore(filePath string) (*DataStore, error) {
	ds := &DataStore{
		filePath: filePath,
		otps:     make(map[string]repository.OTPRecord),
	}

	if filePath != "" {
		_ = ds.loadFromDisk()
	}
	return ds, nil
}

func (ds *DataStore) loadFromDisk() error {
	raw, err := os.ReadFile(ds.filePath)
	if err != nil {
		return err
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	ds.categories = snap.Categories
	ds.users = snap.Users
	ds.addresses = snap.Addresses
	ds.products = snap.Products
	ds.orders = snap.Orders
	ds.merchants = snap.Merchants
	ds.ledgers = snap.Ledgers
	ds.offers = snap.Offers
	ds.cartItems = snap.CartItems
	ds.refreshTokens = snap.RefreshTokens
	return nil
}

func (ds *DataStore) saveToDiskLocked() error {
	if ds.filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(ds.filePath), 0o750); err != nil {
		return err
	}
	snap := snapshot{
		Categories: ds.categories,
		Users:      ds.users,
		Addresses:  ds.addresses,
		Products:   ds.products,
		Orders:     ds.orders,
		Merchants:  ds.merchants,
		Ledgers:       ds.ledgers,
		Offers:        ds.offers,
		CartItems:     ds.cartItems,
		RefreshTokens: ds.refreshTokens,
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := ds.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpPath, ds.filePath)
}

func newID(prefix string) string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return prefix + "-" + time.Now().Format("150405")
	}
	return prefix + "-" + hex.EncodeToString(b)
}
