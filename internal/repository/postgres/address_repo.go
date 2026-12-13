package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type AddressRepo struct {
	pool *pgxpool.Pool
}

func NewAddressRepo(pool *pgxpool.Pool) *AddressRepo {
	return &AddressRepo{pool: pool}
}

const addressSelectCols = `id, user_id, label, recipient_name, phone, address_line, city, state, country, pincode, is_default, created_at, updated_at`

func scanAddress(row pgx.Row) (models.UserAddress, error) {
	var a models.UserAddress
	err := row.Scan(
		&a.ID, &a.UserID, &a.Label, &a.RecipientName, &a.Phone,
		&a.AddressLine, &a.City, &a.State, &a.Country, &a.Pincode,
		&a.IsDefault, &a.CreatedAt, &a.UpdatedAt,
	)
	if err != nil {
		return models.UserAddress{}, mapErr(err)
	}
	return a, nil
}

func (r *AddressRepo) ListByUser(userID string) ([]models.UserAddress, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rows, err := r.pool.Query(ctx, `
		SELECT `+addressSelectCols+`
		FROM user_addresses
		WHERE user_id = $1
		ORDER BY is_default DESC, updated_at DESC, created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.UserAddress, 0)
	for rows.Next() {
		a, scanErr := scanAddress(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *AddressRepo) FindByID(id, userID string) (models.UserAddress, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanAddress(r.pool.QueryRow(ctx, `
		SELECT `+addressSelectCols+`
		FROM user_addresses
		WHERE id = $1 AND user_id = $2
	`, id, userID))
}

func (r *AddressRepo) Create(addr models.UserAddress) (models.UserAddress, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return models.UserAddress{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_addresses WHERE user_id = $1`, addr.UserID).Scan(&existingCount); err != nil {
		return models.UserAddress{}, err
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
		if _, err := tx.Exec(ctx, `
			UPDATE user_addresses SET is_default = FALSE, updated_at = $2
			WHERE user_id = $1 AND is_default = TRUE
		`, addr.UserID, now); err != nil {
			return models.UserAddress{}, err
		}
	}

	created, err := scanAddress(tx.QueryRow(ctx, `
		INSERT INTO user_addresses (
			id, user_id, label, recipient_name, phone, address_line, city, state, country, pincode, is_default, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING `+addressSelectCols+`
	`, addr.ID, addr.UserID, addr.Label, addr.RecipientName, addr.Phone,
		addr.AddressLine, addr.City, addr.State, addr.Country, addr.Pincode,
		addr.IsDefault, addr.CreatedAt, addr.UpdatedAt))
	if err != nil {
		return models.UserAddress{}, err
	}

	if created.IsDefault {
		if err := syncUserAddressTx(ctx, tx, created.UserID, created.AddressLine, created.City, created.State, created.Country, created.Pincode); err != nil {
			return models.UserAddress{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return models.UserAddress{}, err
	}
	return created, nil
}

func (r *AddressRepo) Update(addr models.UserAddress) (models.UserAddress, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return models.UserAddress{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := scanAddress(tx.QueryRow(ctx, `
		SELECT `+addressSelectCols+`
		FROM user_addresses
		WHERE id = $1 AND user_id = $2
		FOR UPDATE
	`, addr.ID, addr.UserID))
	if err != nil {
		return models.UserAddress{}, err
	}

	now := time.Now().UTC()
	if strings.TrimSpace(addr.Label) == "" {
		addr.Label = existing.Label
	}
	if strings.TrimSpace(addr.Country) == "" {
		addr.Country = "India"
	}
	if existing.IsDefault {
		// Prevent stranding a user without any default address during edit.
		addr.IsDefault = true
	}

	if addr.IsDefault {
		if _, err := tx.Exec(ctx, `
			UPDATE user_addresses SET is_default = FALSE, updated_at = $3
			WHERE user_id = $1 AND id <> $2 AND is_default = TRUE
		`, addr.UserID, addr.ID, now); err != nil {
			return models.UserAddress{}, err
		}
	}

	updated, err := scanAddress(tx.QueryRow(ctx, `
		UPDATE user_addresses
		SET label = $3,
			recipient_name = $4,
			phone = $5,
			address_line = $6,
			city = $7,
			state = $8,
			country = $9,
			pincode = $10,
			is_default = $11,
			updated_at = $12
		WHERE id = $1 AND user_id = $2
		RETURNING `+addressSelectCols+`
	`, addr.ID, addr.UserID, addr.Label, addr.RecipientName, addr.Phone,
		addr.AddressLine, addr.City, addr.State, addr.Country, addr.Pincode,
		addr.IsDefault, now))
	if err != nil {
		return models.UserAddress{}, err
	}

	if updated.IsDefault {
		if err := syncUserAddressTx(ctx, tx, updated.UserID, updated.AddressLine, updated.City, updated.State, updated.Country, updated.Pincode); err != nil {
			return models.UserAddress{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return models.UserAddress{}, err
	}
	return updated, nil
}

func (r *AddressRepo) SetDefault(id, userID string) (models.UserAddress, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return models.UserAddress{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := scanAddress(tx.QueryRow(ctx, `
		SELECT `+addressSelectCols+`
		FROM user_addresses
		WHERE id = $1 AND user_id = $2
		FOR UPDATE
	`, id, userID)); err != nil {
		return models.UserAddress{}, err
	}

	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE user_addresses SET is_default = FALSE, updated_at = $3
		WHERE user_id = $1 AND id <> $2 AND is_default = TRUE
	`, userID, id, now); err != nil {
		return models.UserAddress{}, err
	}

	promoted, err := scanAddress(tx.QueryRow(ctx, `
		UPDATE user_addresses
		SET is_default = TRUE, updated_at = $3
		WHERE id = $1 AND user_id = $2
		RETURNING `+addressSelectCols+`
	`, id, userID, now))
	if err != nil {
		return models.UserAddress{}, err
	}

	if err := syncUserAddressTx(ctx, tx, promoted.UserID, promoted.AddressLine, promoted.City, promoted.State, promoted.Country, promoted.Pincode); err != nil {
		return models.UserAddress{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return models.UserAddress{}, err
	}
	return promoted, nil
}

func (r *AddressRepo) Delete(id, userID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var wasDefault bool
	err = tx.QueryRow(ctx, `
		DELETE FROM user_addresses
		WHERE id = $1 AND user_id = $2
		RETURNING is_default
	`, id, userID).Scan(&wasDefault)
	if err != nil {
		return mapErr(err)
	}

	if wasDefault {
		now := time.Now().UTC()
		var nextID string
		scanNextErr := tx.QueryRow(ctx, `
			SELECT id FROM user_addresses
			WHERE user_id = $1
			ORDER BY updated_at DESC, created_at DESC
			LIMIT 1
		`, userID).Scan(&nextID)
		if scanNextErr == nil && nextID != "" {
			promoted, promErr := scanAddress(tx.QueryRow(ctx, `
				UPDATE user_addresses
				SET is_default = TRUE, updated_at = $2
				WHERE id = $1
				RETURNING `+addressSelectCols+`
			`, nextID, now))
			if promErr != nil {
				return promErr
			}
			if syncErr := syncUserAddressTx(ctx, tx, promoted.UserID, promoted.AddressLine, promoted.City, promoted.State, promoted.Country, promoted.Pincode); syncErr != nil {
				return syncErr
			}
		} else if scanNextErr != nil && scanNextErr != pgx.ErrNoRows {
			return scanNextErr
		} else {
			if syncErr := syncUserAddressTx(ctx, tx, userID, "", "", "", "India", ""); syncErr != nil {
				return syncErr
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return nil
}

func syncUserAddressTx(ctx context.Context, tx pgx.Tx, userID, addressLine, city, state, country, pincode string) error {
	_, err := tx.Exec(ctx, `
		UPDATE users
		SET address = $2, city = $3, state = $4, country = $5, pincode = $6
		WHERE id = $1
	`, userID, addressLine, city, state, country, pincode)
	return err
}

var _ repository.AddressRepository = (*AddressRepo)(nil)
