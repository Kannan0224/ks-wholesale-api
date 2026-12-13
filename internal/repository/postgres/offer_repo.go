package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type OfferRepo struct {
	pool *pgxpool.Pool
}

func NewOfferRepo(pool *pgxpool.Pool) *OfferRepo {
	return &OfferRepo{pool: pool}
}

const offerSelectCols = `id, product_id, product_name, scope, target_id, target_label, pricing_mode, value, min_qty, label_text, label_color, active, starts_at, ends_at, created_by, created_at, updated_at`

func scanOffer(row pgx.Row) (models.SpecialOffer, error) {
	var o models.SpecialOffer
	var startsAt, endsAt sql.NullTime
	err := row.Scan(
		&o.ID, &o.ProductID, &o.ProductName, &o.Scope, &o.TargetID, &o.TargetLabel,
		&o.PricingMode, &o.Value, &o.MinQty, &o.LabelText, &o.LabelColor, &o.Active,
		&startsAt, &endsAt, &o.CreatedBy, &o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		return models.SpecialOffer{}, mapErr(err)
	}
	if startsAt.Valid {
		t := startsAt.Time
		o.StartsAt = &t
	}
	if endsAt.Valid {
		t := endsAt.Time
		o.EndsAt = &t
	}
	return o, nil
}

func (r *OfferRepo) List(filter repository.OfferFilter) ([]models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var clauses []string
	var args []any

	if scope := strings.TrimSpace(filter.Scope); scope != "" && scope != "all" {
		args = append(args, scope)
		clauses = append(clauses, fmt.Sprintf("scope = $%d", len(args)))
	}
	if pid := strings.TrimSpace(filter.ProductID); pid != "" {
		args = append(args, pid)
		clauses = append(clauses, fmt.Sprintf("product_id = $%d", len(args)))
	}
	if tid := strings.TrimSpace(filter.TargetID); tid != "" {
		args = append(args, tid)
		clauses = append(clauses, fmt.Sprintf("target_id = $%d", len(args)))
	}
	if filter.ActiveOnly {
		clauses = append(clauses, "active = TRUE")
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		args = append(args, "%"+search+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf("(product_name ILIKE $%d OR target_label ILIKE $%d OR label_text ILIKE $%d)", n, n, n))
	}

	query := `SELECT ` + offerSelectCols + ` FROM special_offers`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += ` ORDER BY updated_at DESC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.SpecialOffer, 0)
	for rows.Next() {
		o, scanErr := scanOffer(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (r *OfferRepo) FindByID(id string) (models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanOffer(r.pool.QueryRow(ctx, `SELECT `+offerSelectCols+` FROM special_offers WHERE id = $1`, id))
}

func (r *OfferRepo) Upsert(offer models.SpecialOffer) (models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	if offer.ID == "" {
		offer.ID = newID("ofr")
	}
	if offer.CreatedAt.IsZero() {
		offer.CreatedAt = now
	}
	offer.UpdatedAt = now
	if offer.MinQty <= 0 {
		offer.MinQty = 1
	}

	saved, err := scanOffer(r.pool.QueryRow(ctx, `
		INSERT INTO special_offers (
			id, product_id, product_name, scope, target_id, target_label,
			pricing_mode, value, min_qty, label_text, label_color, active,
			starts_at, ends_at, created_by, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		ON CONFLICT (product_id, scope, target_id) DO UPDATE SET
			product_name = EXCLUDED.product_name,
			target_label = EXCLUDED.target_label,
			pricing_mode = EXCLUDED.pricing_mode,
			value = EXCLUDED.value,
			min_qty = EXCLUDED.min_qty,
			label_text = EXCLUDED.label_text,
			label_color = EXCLUDED.label_color,
			active = EXCLUDED.active,
			starts_at = EXCLUDED.starts_at,
			ends_at = EXCLUDED.ends_at,
			updated_at = EXCLUDED.updated_at
		RETURNING `+offerSelectCols,
		offer.ID, offer.ProductID, offer.ProductName, offer.Scope, offer.TargetID, offer.TargetLabel,
		offer.PricingMode, offer.Value, offer.MinQty, offer.LabelText, offer.LabelColor, offer.Active,
		offer.StartsAt, offer.EndsAt, offer.CreatedBy, offer.CreatedAt, offer.UpdatedAt,
	))
	return saved, err
}

func (r *OfferRepo) Update(offer models.SpecialOffer) (models.SpecialOffer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	offer.UpdatedAt = time.Now().UTC()
	return scanOffer(r.pool.QueryRow(ctx, `
		UPDATE special_offers
		SET product_name = $2, target_label = $3, pricing_mode = $4, value = $5,
		    min_qty = $6, label_text = $7, label_color = $8, active = $9,
		    starts_at = $10, ends_at = $11, updated_at = $12
		WHERE id = $1
		RETURNING `+offerSelectCols,
		offer.ID, offer.ProductName, offer.TargetLabel, offer.PricingMode, offer.Value,
		offer.MinQty, offer.LabelText, offer.LabelColor, offer.Active,
		offer.StartsAt, offer.EndsAt, offer.UpdatedAt,
	))
}

func (r *OfferRepo) Delete(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tag, err := r.pool.Exec(ctx, `DELETE FROM special_offers WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return repository.ErrNotFound
	}
	return nil
}
