package store

import (
	"sort"
	"strings"
	"time"

	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type AddressRepo struct{ ds *DataStore }

func NewAddressRepo(ds *DataStore) *AddressRepo { return &AddressRepo{ds: ds} }

func (r *AddressRepo) ListByUser(userID string) ([]models.UserAddress, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	out := make([]models.UserAddress, 0)
	for _, a := range r.ds.addresses {
		if a.UserID == userID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

func (r *AddressRepo) FindByID(id, userID string) (models.UserAddress, error) {
	r.ds.mu.RLock()
	defer r.ds.mu.RUnlock()

	for _, a := range r.ds.addresses {
		if a.ID == id && a.UserID == userID {
			return a, nil
		}
	}
	return models.UserAddress{}, repository.ErrNotFound
}

func (r *AddressRepo) Create(addr models.UserAddress) (models.UserAddress, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	existingCount := 0
	for _, a := range r.ds.addresses {
		if a.UserID == addr.UserID {
			existingCount++
		}
	}

	now := time.Now().UTC()
	if strings.TrimSpace(addr.ID) == "" {
		addr.ID = newID("addr")
	}
	if strings.TrimSpace(addr.Label) == "" {
		addr.Label = "Home"
	}
	if strings.TrimSpace(addr.Country) == "" {
		addr.Country = "India"
	}
	if existingCount == 0 {
		addr.IsDefault = true
	}
	if addr.CreatedAt.IsZero() {
		addr.CreatedAt = now
	}
	addr.UpdatedAt = now

	if addr.IsDefault {
		for i := range r.ds.addresses {
			if r.ds.addresses[i].UserID == addr.UserID && r.ds.addresses[i].IsDefault {
				r.ds.addresses[i].IsDefault = false
				r.ds.addresses[i].UpdatedAt = now
			}
		}
		r.syncUserPrimaryLocked(addr.UserID, addr.AddressLine, addr.City, addr.State, addr.Country, addr.Pincode)
	}

	r.ds.addresses = append(r.ds.addresses, addr)
	_ = r.ds.saveToDiskLocked()
	return addr, nil
}

func (r *AddressRepo) Update(addr models.UserAddress) (models.UserAddress, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	idx := -1
	for i := range r.ds.addresses {
		if r.ds.addresses[i].ID == addr.ID && r.ds.addresses[i].UserID == addr.UserID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return models.UserAddress{}, repository.ErrNotFound
	}

	existing := r.ds.addresses[idx]
	now := time.Now().UTC()
	if strings.TrimSpace(addr.Label) == "" {
		addr.Label = existing.Label
	}
	if strings.TrimSpace(addr.Country) == "" {
		addr.Country = "India"
	}
	if existing.IsDefault {
		addr.IsDefault = true
	}
	addr.CreatedAt = existing.CreatedAt
	addr.UpdatedAt = now

	if addr.IsDefault {
		for i := range r.ds.addresses {
			if r.ds.addresses[i].UserID == addr.UserID && r.ds.addresses[i].ID != addr.ID && r.ds.addresses[i].IsDefault {
				r.ds.addresses[i].IsDefault = false
				r.ds.addresses[i].UpdatedAt = now
			}
		}
		r.syncUserPrimaryLocked(addr.UserID, addr.AddressLine, addr.City, addr.State, addr.Country, addr.Pincode)
	}

	r.ds.addresses[idx] = addr
	_ = r.ds.saveToDiskLocked()
	return addr, nil
}

func (r *AddressRepo) SetDefault(id, userID string) (models.UserAddress, error) {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	idx := -1
	for i := range r.ds.addresses {
		if r.ds.addresses[i].ID == id && r.ds.addresses[i].UserID == userID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return models.UserAddress{}, repository.ErrNotFound
	}

	now := time.Now().UTC()
	for i := range r.ds.addresses {
		if r.ds.addresses[i].UserID == userID {
			r.ds.addresses[i].IsDefault = (i == idx)
			r.ds.addresses[i].UpdatedAt = now
		}
	}
	promoted := r.ds.addresses[idx]
	r.syncUserPrimaryLocked(promoted.UserID, promoted.AddressLine, promoted.City, promoted.State, promoted.Country, promoted.Pincode)
	_ = r.ds.saveToDiskLocked()
	return promoted, nil
}

func (r *AddressRepo) Delete(id, userID string) error {
	r.ds.mu.Lock()
	defer r.ds.mu.Unlock()

	idx := -1
	for i := range r.ds.addresses {
		if r.ds.addresses[i].ID == id && r.ds.addresses[i].UserID == userID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return repository.ErrNotFound
	}

	wasDefault := r.ds.addresses[idx].IsDefault
	r.ds.addresses = append(r.ds.addresses[:idx], r.ds.addresses[idx+1:]...)

	if wasDefault {
		now := time.Now().UTC()
		bestIdx := -1
		for i := range r.ds.addresses {
			if r.ds.addresses[i].UserID == userID {
				if bestIdx == -1 || r.ds.addresses[i].UpdatedAt.After(r.ds.addresses[bestIdx].UpdatedAt) {
					bestIdx = i
				}
			}
		}
		if bestIdx != -1 {
			r.ds.addresses[bestIdx].IsDefault = true
			r.ds.addresses[bestIdx].UpdatedAt = now
			p := r.ds.addresses[bestIdx]
			r.syncUserPrimaryLocked(p.UserID, p.AddressLine, p.City, p.State, p.Country, p.Pincode)
		} else {
			r.syncUserPrimaryLocked(userID, "", "", "", "India", "")
		}
	}

	_ = r.ds.saveToDiskLocked()
	return nil
}

func (r *AddressRepo) syncUserPrimaryLocked(userID, addressLine, city, state, country, pincode string) {
	for i := range r.ds.users {
		if r.ds.users[i].ID == userID {
			r.ds.users[i].Address = addressLine
			r.ds.users[i].City = city
			r.ds.users[i].State = state
			r.ds.users[i].Country = country
			r.ds.users[i].Pincode = pincode
			return
		}
	}
}
