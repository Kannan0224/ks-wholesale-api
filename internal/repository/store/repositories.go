package store

import (
	"math"
	"sort"
	"strings"
	"time"

	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type CategoryRepo struct{ ds *DataStore }
type UserRepo struct{ ds *DataStore }
type ProductRepo struct{ ds *DataStore }
type OrderRepo struct{ ds *DataStore }
type MerchantRepo struct{ ds *DataStore }
type OfferRepo struct{ ds *DataStore }

func NewCategoryRepo(ds *DataStore) *CategoryRepo { return &CategoryRepo{ds: ds} }
func NewUserRepo(ds *DataStore) *UserRepo         { return &UserRepo{ds: ds} }
func NewProductRepo(ds *DataStore) *ProductRepo   { return &ProductRepo{ds: ds} }
func NewOrderRepo(ds *DataStore) *OrderRepo       { return &OrderRepo{ds: ds} }
func NewMerchantRepo(ds *DataStore) *MerchantRepo { return &MerchantRepo{ds: ds} }
func NewOfferRepo(ds *DataStore) *OfferRepo       { return &OfferRepo{ds: ds} }

// --- CategoryRepository ---

func (r *CategoryRepo) List() ([]models.Category, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	out := make([]models.Category, len(r.ds.categories))
	copy(out, r.ds.categories)
	sort.Slice(out, func(i, j int) bool { return out[i].SortOrder < out[j].SortOrder })
	return out, nil
}

func (r *CategoryRepo) Upsert(category models.Category) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, c := range r.ds.categories {
		if c.ID == category.ID || c.Slug == category.Slug {
			r.ds.categories[i] = category
			_ = r.ds.saveToDiskLocked()
			return nil
		}
	}
	r.ds.categories = append(r.ds.categories, category)
	_ = r.ds.saveToDiskLocked()
	return nil
}

// --- UserRepository ---

func (r *UserRepo) List(search string) ([]models.User, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(search))
	out := make([]models.User, 0)
	for _, u := range r.ds.users {
		if u.Role == models.RoleAdmin {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(u.Name), q) &&
				!strings.Contains(strings.ToLower(u.Phone), q) &&
				!strings.Contains(strings.ToLower(u.City), q) {
				continue
			}
		}
		out = append(out, u)
		if len(out) >= 100 {
			break
		}
	}
	return out, nil
}

func (r *UserRepo) FindByID(id string) (models.User, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, u := range r.ds.users {
		if u.ID == id {
			u.HasPassword = u.PasswordHash != ""
			return u, nil
		}
	}
	return models.User{}, repository.ErrNotFound
}

func (r *UserRepo) FindByPhone(phone string) (models.User, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, u := range r.ds.users {
		if u.Phone == phone {
			u.HasPassword = u.PasswordHash != ""
			return u, nil
		}
	}
	return models.User{}, repository.ErrNotFound
}

func (r *UserRepo) FindByEmail(email string) (models.User, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	clean := strings.TrimSpace(email)
	if clean == "" {
		return models.User{}, repository.ErrNotFound
	}
	for _, u := range r.ds.users {
		if u.Email != "" && strings.EqualFold(u.Email, clean) {
			u.HasPassword = u.PasswordHash != ""
			return u, nil
		}
	}
	return models.User{}, repository.ErrNotFound
}

func (r *UserRepo) Create(user models.User) (models.User, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	user.Email = strings.TrimSpace(user.Email)
	for _, u := range r.ds.users {
		if u.Phone == user.Phone || (user.Email != "" && u.Email != "" && strings.EqualFold(u.Email, user.Email)) {
			return models.User{}, repository.ErrAlreadyExists
		}
	}
	if user.ID == "" {
		user.ID = newID("usr")
	}
	if user.CreatedAt.IsZero() {
		user.CreatedAt = time.Now().UTC()
	}
	user.HasPassword = user.PasswordHash != ""
	r.ds.users = append(r.ds.users, user)
	_ = r.ds.saveToDiskLocked()
	return user, nil
}

func (r *UserRepo) Update(user models.User) (models.User, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, u := range r.ds.users {
		if u.ID == user.ID {
			user.HasPassword = user.PasswordHash != ""
			r.ds.users[i] = user
			_ = r.ds.saveToDiskLocked()
			return user, nil
		}
	}
	return models.User{}, repository.ErrNotFound
}

func (r *UserRepo) UpdatePassword(userID, passwordHash string) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, u := range r.ds.users {
		if u.ID == userID {
			r.ds.users[i].PasswordHash = passwordHash
			r.ds.users[i].HasPassword = passwordHash != ""
			_ = r.ds.saveToDiskLocked()
			return nil
		}
	}
	return repository.ErrNotFound
}

func (r *UserRepo) SaveOTP(phone, code string, expiresAt time.Time) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	r.ds.otps[phone] = repository.OTPRecord{
		Phone:     phone,
		Code:      code,
		ExpiresAt: expiresAt,
		Attempts:  0,
	}
	return nil
}

func (r *UserRepo) GetOTP(phone string) (repository.OTPRecord, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	rec, ok := r.ds.otps[phone]
	if !ok {
		return repository.OTPRecord{}, repository.ErrNotFound
	}
	return rec, nil
}

func (r *UserRepo) ClaimOTPAttempt(phone string, maxAttempts int) (repository.OTPRecord, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	rec, ok := r.ds.otps[phone]
	if !ok {
		return repository.OTPRecord{}, repository.ErrNotFound
	}
	if rec.Attempts >= maxAttempts || time.Now().UTC().After(rec.ExpiresAt) {
		delete(r.ds.otps, phone)
		return repository.OTPRecord{}, repository.ErrNotFound
	}
	rec.Attempts++
	r.ds.otps[phone] = rec
	return rec, nil
}

func (r *UserRepo) DeleteOTP(phone string) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	delete(r.ds.otps, phone)
	return nil
}

// --- ProductRepository ---

func (r *ProductRepo) List(filter repository.ProductFilter) ([]models.Product, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(filter.Search))
	cat := strings.ToLower(strings.TrimSpace(filter.Category))

	out := make([]models.Product, 0, len(r.ds.products))
	for _, p := range r.ds.products {
		if filter.InStockOnly && !p.InStock {
			continue
		}
		if filter.Featured && !p.Featured {
			continue
		}
		if cat != "" && cat != "all" && cat != "all items" && cat != "all staples" {
			if strings.ToLower(p.Category) != cat && strings.ToLower(p.CategoryID) != cat {
				continue
			}
		}
		if q != "" {
			matches := strings.Contains(strings.ToLower(p.NameEn), q) ||
				strings.Contains(strings.ToLower(p.NameTa), q) ||
				strings.Contains(strings.ToLower(p.Brand), q) ||
				strings.Contains(strings.ToLower(p.SKU), q) ||
				strings.Contains(strings.ToLower(p.Category), q)
			if !matches {
				continue
			}
		}
		out = append(out, p)
	}

	switch filter.SortBy {
	case "price-asc":
		sort.Slice(out, func(i, j int) bool { return out[i].SellingPrice < out[j].SellingPrice })
	case "price-desc":
		sort.Slice(out, func(i, j int) bool { return out[i].SellingPrice > out[j].SellingPrice })
	case "discount":
		sort.Slice(out, func(i, j int) bool { return out[i].DiscountPercent > out[j].DiscountPercent })
	default:
		sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	}

	return out, nil
}

func (r *ProductRepo) FindByID(id string) (models.Product, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, p := range r.ds.products {
		if p.ID == id {
			return p, nil
		}
	}
	return models.Product{}, repository.ErrNotFound
}

func (r *ProductRepo) Create(product models.Product) (models.Product, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	now := time.Now().UTC()
	if product.ID == "" {
		product.ID = newID("prod")
	}
	if product.SKU == "" {
		product.SKU = "KS-" + strings.ToUpper(strings.TrimPrefix(product.ID, "prod-"))
	}
	product.CreatedAt = now
	product.UpdatedAt = now
	product.ApplyPricing()
	r.ds.products = append([]models.Product{product}, r.ds.products...)
	_ = r.ds.saveToDiskLocked()
	return product, nil
}

func (r *ProductRepo) Update(product models.Product) (models.Product, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, existing := range r.ds.products {
		if existing.ID == product.ID {
			product.CreatedAt = existing.CreatedAt
			product.UpdatedAt = time.Now().UTC()
			product.ApplyPricing()
			r.ds.products[i] = product
			_ = r.ds.saveToDiskLocked()
			return product, nil
		}
	}
	return models.Product{}, repository.ErrNotFound
}

func (r *ProductRepo) ReserveStock(id string, qty int) (models.Product, error) {
	if qty <= 0 {
		return models.Product{}, repository.ErrInvalidAmount
	}
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, existing := range r.ds.products {
		if existing.ID == id {
			if existing.StockQty < qty {
				return models.Product{}, repository.ErrInsufficientStock
			}
			existing.StockQty -= qty
			existing.InStock = existing.StockQty > 0
			existing.UpdatedAt = time.Now().UTC()
			r.ds.products[i] = existing
			_ = r.ds.saveToDiskLocked()
			return existing, nil
		}
	}
	return models.Product{}, repository.ErrNotFound
}

func (r *ProductRepo) ReleaseStock(id string, qty int) error {
	if qty <= 0 {
		return nil
	}
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, existing := range r.ds.products {
		if existing.ID == id {
			existing.StockQty += qty
			existing.InStock = existing.StockQty > 0
			existing.UpdatedAt = time.Now().UTC()
			r.ds.products[i] = existing
			_ = r.ds.saveToDiskLocked()
			return nil
		}
	}
	return repository.ErrNotFound
}

// --- OrderRepository ---

func (r *OrderRepo) List(filter repository.OrderFilter) ([]models.Order, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(filter.Search))
	month := strings.TrimSpace(filter.Month)
	buyerType := strings.ToLower(strings.TrimSpace(filter.BuyerType))
	status := strings.ToLower(strings.TrimSpace(filter.Status))

	out := make([]models.Order, 0, len(r.ds.orders))
	for _, o := range r.ds.orders {
		if filter.UserID != "" && o.UserID != filter.UserID {
			continue
		}
		if month != "" && month != "all" && o.MonthKey != month {
			continue
		}
		if buyerType != "" && buyerType != "all" && string(o.BuyerType) != buyerType {
			continue
		}
		if status != "" && status != "all" {
			if status == "active" {
				if o.Status == models.OrderDelivered || o.Status == models.OrderCancelled {
					continue
				}
			} else if string(o.Status) != status {
				continue
			}
		}
		if q != "" {
			matches := strings.Contains(strings.ToLower(o.OrderNo), q) ||
				strings.Contains(strings.ToLower(o.BuyerName), q) ||
				strings.Contains(strings.ToLower(o.BuyerPhone), q)
			if !matches {
				continue
			}
		}
		out = append(out, o)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *OrderRepo) FindByID(id string) (models.Order, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, o := range r.ds.orders {
		if o.ID == id {
			return o, nil
		}
	}
	return models.Order{}, repository.ErrNotFound
}

func (r *OrderRepo) Create(order models.Order) (models.Order, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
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
	r.ds.orders = append([]models.Order{order}, r.ds.orders...)
	_ = r.ds.saveToDiskLocked()
	return order, nil
}

func (r *OrderRepo) UpdateStatus(id string, status models.OrderStatus) (models.Order, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, o := range r.ds.orders {
		if o.ID == id {
			r.ds.orders[i].Status = status
			r.ds.orders[i].UpdatedAt = time.Now().UTC()
			_ = r.ds.saveToDiskLocked()
			return r.ds.orders[i], nil
		}
	}
	return models.Order{}, repository.ErrNotFound
}

// --- MerchantRepository ---

func (r *MerchantRepo) List(filter repository.MerchantFilter) ([]models.Merchant, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(filter.Search))
	status := strings.ToLower(strings.TrimSpace(filter.Status))

	out := make([]models.Merchant, 0, len(r.ds.merchants))
	for _, m := range r.ds.merchants {
		if status != "" && status != "all" && string(m.Status) != status {
			continue
		}
		if q != "" {
			matches := strings.Contains(strings.ToLower(m.BusinessName), q) ||
				strings.Contains(strings.ToLower(m.OwnerName), q) ||
				strings.Contains(strings.ToLower(m.Phone), q) ||
				strings.Contains(strings.ToLower(m.City), q)
			if !matches {
				continue
			}
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (r *MerchantRepo) FindByID(id string) (models.Merchant, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, m := range r.ds.merchants {
		if m.ID == id {
			return m, nil
		}
	}
	return models.Merchant{}, repository.ErrNotFound
}

func (r *MerchantRepo) FindByPhone(phone string) (models.Merchant, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, m := range r.ds.merchants {
		if m.Phone == phone {
			return m, nil
		}
	}
	return models.Merchant{}, repository.ErrNotFound
}

func (r *MerchantRepo) CreateWithOpeningDebt(merchant models.Merchant, openingDebt float64, note, createdBy string) (models.Merchant, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	if openingDebt < 0 {
		return models.Merchant{}, repository.ErrInvalidAmount
	}
	for _, existing := range r.ds.merchants {
		if existing.Phone == merchant.Phone {
			return models.Merchant{}, repository.ErrAlreadyExists
		}
	}
	now := time.Now().UTC()
	if merchant.ID == "" {
		merchant.ID = newID("merch")
	}
	if merchant.Status == "" {
		merchant.Status = models.MerchantActive
	}
	merchant.OutstandingDebt = math.Round(openingDebt*100) / 100
	merchant.CreatedAt = now
	merchant.UpdatedAt = now
	r.ds.merchants = append([]models.Merchant{merchant}, r.ds.merchants...)

	if merchant.OutstandingDebt > 0 {
		if note == "" {
			note = "Opening debt recorded by Admin"
		}
		r.ds.ledgers = append([]models.MerchantLedgerEntry{{
			ID:           newID("ldg"),
			MerchantID:   merchant.ID,
			Type:         models.LedgerOpening,
			Amount:       merchant.OutstandingDebt,
			BalanceAfter: merchant.OutstandingDebt,
			Note:         note,
			CreatedBy:    createdBy,
			CreatedAt:    now,
		}}, r.ds.ledgers...)
	}

	_ = r.ds.saveToDiskLocked()
	return merchant, nil
}

func (r *MerchantRepo) Update(merchant models.Merchant) (models.Merchant, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, m := range r.ds.merchants {
		if m.ID == merchant.ID {
			merchant.CreatedAt = m.CreatedAt
			merchant.UpdatedAt = time.Now().UTC()
			r.ds.merchants[i] = merchant
			_ = r.ds.saveToDiskLocked()
			return merchant, nil
		}
	}
	return models.Merchant{}, repository.ErrNotFound
}

func (r *MerchantRepo) ListLedger(merchantID string) ([]models.MerchantLedgerEntry, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	found := false
	for _, m := range r.ds.merchants {
		if m.ID == merchantID {
			found = true
			break
		}
	}
	if !found {
		return nil, repository.ErrNotFound
	}

	out := make([]models.MerchantLedgerEntry, 0)
	for _, l := range r.ds.ledgers {
		if l.MerchantID == merchantID {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *MerchantRepo) RecordLedgerEntry(merchantID string, entryType models.LedgerEntryType, amount float64, note, createdBy string) (models.Merchant, models.MerchantLedgerEntry, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	amount = math.Round(amount*100) / 100
	if amount <= 0 {
		return models.Merchant{}, models.MerchantLedgerEntry{}, repository.ErrInvalidAmount
	}

	idx := -1
	for i, m := range r.ds.merchants {
		if m.ID == merchantID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return models.Merchant{}, models.MerchantLedgerEntry{}, repository.ErrNotFound
	}

	m := r.ds.merchants[idx]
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

	now := time.Now().UTC()
	m.UpdatedAt = now
	r.ds.merchants[idx] = m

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
	r.ds.ledgers = append([]models.MerchantLedgerEntry{entry}, r.ds.ledgers...)
	_ = r.ds.saveToDiskLocked()
	return m, entry, nil
}

// --- OfferRepository ---

func (r *OfferRepo) List(filter repository.OfferFilter) ([]models.SpecialOffer, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	scope := strings.TrimSpace(filter.Scope)
	q := strings.ToLower(strings.TrimSpace(filter.Search))
	out := make([]models.SpecialOffer, 0, len(r.ds.offers))
	for _, o := range r.ds.offers {
		if scope != "" && scope != "all" && string(o.Scope) != scope {
			continue
		}
		if filter.ProductID != "" && o.ProductID != filter.ProductID {
			continue
		}
		if filter.TargetID != "" && o.TargetID != filter.TargetID {
			continue
		}
		if filter.ActiveOnly && !o.Active {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(o.ProductName), q) &&
				!strings.Contains(strings.ToLower(o.TargetLabel), q) &&
				!strings.Contains(strings.ToLower(o.LabelText), q) {
				continue
			}
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (r *OfferRepo) FindByID(id string) (models.SpecialOffer, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()
	for _, o := range r.ds.offers {
		if o.ID == id {
			return o, nil
		}
	}
	return models.SpecialOffer{}, repository.ErrNotFound
}

func (r *OfferRepo) Upsert(offer models.SpecialOffer) (models.SpecialOffer, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	now := time.Now().UTC()
	for i, existing := range r.ds.offers {
		if existing.ProductID == offer.ProductID && existing.Scope == offer.Scope && existing.TargetID == offer.TargetID {
			offer.ID = existing.ID
			offer.CreatedAt = existing.CreatedAt
			offer.UpdatedAt = now
			r.ds.offers[i] = offer
			_ = r.ds.saveToDiskLocked()
			return offer, nil
		}
	}
	if offer.ID == "" {
		offer.ID = newID("ofr")
	}
	if offer.CreatedAt.IsZero() {
		offer.CreatedAt = now
	}
	offer.UpdatedAt = now
	r.ds.offers = append([]models.SpecialOffer{offer}, r.ds.offers...)
	_ = r.ds.saveToDiskLocked()
	return offer, nil
}

func (r *OfferRepo) Update(offer models.SpecialOffer) (models.SpecialOffer, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, existing := range r.ds.offers {
		if existing.ID == offer.ID {
			offer.CreatedAt = existing.CreatedAt
			offer.UpdatedAt = time.Now().UTC()
			r.ds.offers[i] = offer
			_ = r.ds.saveToDiskLocked()
			return offer, nil
		}
	}
	return models.SpecialOffer{}, repository.ErrNotFound
}

func (r *OfferRepo) Delete(id string) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()
	for i, existing := range r.ds.offers {
		if existing.ID == id {
			r.ds.offers = append(r.ds.offers[:i], r.ds.offers[i+1:]...)
			_ = r.ds.saveToDiskLocked()
			return nil
		}
	}
	return repository.ErrNotFound
}
