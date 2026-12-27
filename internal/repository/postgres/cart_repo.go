package postgres

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

// CartRepo stores per-user shopping cart items in Postgres.
type CartRepo struct {
	pool *pgxpool.Pool
}

// NewCartRepo constructs a Postgres-backed CartRepository.
func NewCartRepo(pool *pgxpool.Pool) *CartRepo {
	return &CartRepo{pool: pool}
}

func (r *CartRepo) ListByUser(userID string) ([]models.CartItemRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rows, err := r.pool.Query(ctx, `
		SELECT user_id, product_id, variant_id, qty, created_at, updated_at
		FROM cart_items
		WHERE user_id = $1
		ORDER BY created_at ASC, product_id ASC, variant_id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.CartItemRecord, 0)
	for rows.Next() {
		var item models.CartItemRecord
		if scanErr := rows.Scan(
			&item.UserID,
			&item.ProductID,
			&item.VariantID,
			&item.Qty,
			&item.CreatedAt,
			&item.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *CartRepo) UpsertItem(userID, productID, variantID string, qty int) error {
	if qty <= 0 {
		return r.RemoveItem(userID, productID, variantID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		INSERT INTO cart_items (user_id, product_id, variant_id, qty, created_at, updated_at)
		VALUES ($1, $2, $3, $4, NOW(), NOW())
		ON CONFLICT (user_id, product_id, variant_id) DO UPDATE
		SET qty = EXCLUDED.qty,
		    updated_at = NOW()
	`, userID, strings.TrimSpace(productID), strings.TrimSpace(variantID), qty)
	return err
}

func (r *CartRepo) AddOrIncrement(userID, productID, variantID string, delta int, maxStock int) error {
	if delta <= 0 || maxStock <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		INSERT INTO cart_items (user_id, product_id, variant_id, qty, created_at, updated_at)
		VALUES ($1, $2, $3, LEAST($4::int, $5::int), NOW(), NOW())
		ON CONFLICT (user_id, product_id, variant_id) DO UPDATE
		SET qty = LEAST(cart_items.qty + EXCLUDED.qty, $5::int),
		    updated_at = NOW()
	`, userID, strings.TrimSpace(productID), strings.TrimSpace(variantID), delta, maxStock)
	return err
}

func (r *CartRepo) MergeItems(userID string, items []models.CartItemRecord, replace bool, maxStockByKey map[string]int) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if replace {
		if _, err := tx.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1`, userID); err != nil {
			return err
		}
	}

	for _, item := range items {
		productID := strings.TrimSpace(item.ProductID)
		variantID := strings.TrimSpace(item.VariantID)
		key := repository.CartLineKey(productID, variantID)
		maxStock := maxStockByKey[key]
		if item.Qty <= 0 || maxStock <= 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO cart_items (user_id, product_id, variant_id, qty, created_at, updated_at)
			VALUES ($1, $2, $3, LEAST($4::int, $5::int), NOW(), NOW())
			ON CONFLICT (user_id, product_id, variant_id) DO UPDATE
			SET qty = LEAST(cart_items.qty + EXCLUDED.qty, $5::int),
			    updated_at = NOW()
		`, userID, productID, variantID, item.Qty, maxStock); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

func (r *CartRepo) RemoveItem(userID, productID, variantID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		DELETE FROM cart_items
		WHERE user_id = $1 AND product_id = $2 AND variant_id = $3
	`, userID, strings.TrimSpace(productID), strings.TrimSpace(variantID))
	return err
}

func (r *CartRepo) Clear(userID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1`, userID)
	return err
}
