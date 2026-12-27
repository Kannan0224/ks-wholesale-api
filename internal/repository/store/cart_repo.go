package store

import (
	"sort"
	"strings"
	"time"

	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

// CartRepo stores per-user shopping cart items inside the in-memory/file DataStore.
type CartRepo struct{ ds *DataStore }

// NewCartRepo constructs a DataStore-backed CartRepository.
func NewCartRepo(ds *DataStore) *CartRepo { return &CartRepo{ds: ds} }

func (r *CartRepo) ListByUser(userID string) ([]models.CartItemRecord, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	out := make([]models.CartItemRecord, 0)
	for _, item := range r.ds.cartItems {
		if item.UserID == userID {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		if out[i].ProductID != out[j].ProductID {
			return out[i].ProductID < out[j].ProductID
		}
		return out[i].VariantID < out[j].VariantID
	})
	return out, nil
}

func (r *CartRepo) UpsertItem(userID, productID, variantID string, qty int) error {
	if qty <= 0 {
		return r.RemoveItem(userID, productID, variantID)
	}
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	r.upsertLocked(userID, productID, variantID, qty, false, qty)
	_ = r.ds.saveToDiskLocked()
	return nil
}

func (r *CartRepo) AddOrIncrement(userID, productID, variantID string, delta int, maxStock int) error {
	if delta <= 0 || maxStock <= 0 {
		return nil
	}
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	r.upsertLocked(userID, productID, variantID, delta, true, maxStock)
	_ = r.ds.saveToDiskLocked()
	return nil
}

func (r *CartRepo) MergeItems(userID string, items []models.CartItemRecord, replace bool, maxStockByKey map[string]int) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	if replace {
		r.clearLocked(userID)
	}
	for _, item := range items {
		productID := strings.TrimSpace(item.ProductID)
		variantID := strings.TrimSpace(item.VariantID)
		key := repository.CartLineKey(productID, variantID)
		maxStock := maxStockByKey[key]
		if item.Qty <= 0 || maxStock <= 0 {
			continue
		}
		r.upsertLocked(userID, productID, variantID, item.Qty, true, maxStock)
	}
	_ = r.ds.saveToDiskLocked()
	return nil
}

func (r *CartRepo) RemoveItem(userID, productID, variantID string) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	pid := strings.TrimSpace(productID)
	vid := strings.TrimSpace(variantID)
	filtered := r.ds.cartItems[:0]
	for _, item := range r.ds.cartItems {
		if item.UserID == userID && item.ProductID == pid && item.VariantID == vid {
			continue
		}
		filtered = append(filtered, item)
	}
	r.ds.cartItems = filtered
	_ = r.ds.saveToDiskLocked()
	return nil
}

func (r *CartRepo) Clear(userID string) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	r.clearLocked(userID)
	_ = r.ds.saveToDiskLocked()
	return nil
}

func (r *CartRepo) clearLocked(userID string) {
	filtered := r.ds.cartItems[:0]
	for _, item := range r.ds.cartItems {
		if item.UserID != userID {
			filtered = append(filtered, item)
		}
	}
	r.ds.cartItems = filtered
}

func (r *CartRepo) upsertLocked(userID, productID, variantID string, qtyDeltaOrExact int, add bool, maxStock int) {
	pid := strings.TrimSpace(productID)
	vid := strings.TrimSpace(variantID)
	now := time.Now().UTC()

	for i := range r.ds.cartItems {
		if r.ds.cartItems[i].UserID == userID && r.ds.cartItems[i].ProductID == pid && r.ds.cartItems[i].VariantID == vid {
			nextQty := qtyDeltaOrExact
			if add {
				nextQty = r.ds.cartItems[i].Qty + qtyDeltaOrExact
			}
			if maxStock > 0 && nextQty > maxStock {
				nextQty = maxStock
			}
			r.ds.cartItems[i].Qty = nextQty
			r.ds.cartItems[i].UpdatedAt = now
			return
		}
	}

	initialQty := qtyDeltaOrExact
	if maxStock > 0 && initialQty > maxStock {
		initialQty = maxStock
	}
	r.ds.cartItems = append(r.ds.cartItems, models.CartItemRecord{
		UserID:    userID,
		ProductID: pid,
		VariantID: vid,
		Qty:       initialQty,
		CreatedAt: now,
		UpdatedAt: now,
	})
}
