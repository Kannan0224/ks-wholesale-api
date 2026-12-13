package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/models"
)

type CategoryRepo struct {
	pool *pgxpool.Pool
}

func NewCategoryRepo(pool *pgxpool.Pool) *CategoryRepo {
	return &CategoryRepo{pool: pool}
}

func (r *CategoryRepo) List() ([]models.Category, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rows, err := r.pool.Query(ctx, `
		SELECT id, slug, label, icon, sort_order
		FROM categories
		ORDER BY sort_order ASC, label ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.Category, 0)
	for rows.Next() {
		var c models.Category
		if err := rows.Scan(&c.ID, &c.Slug, &c.Label, &c.Icon, &c.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *CategoryRepo) Upsert(cat models.Category) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	if cat.ID == "" {
		cat.ID = newID("cat")
	}

	_, err := r.pool.Exec(ctx, `
		INSERT INTO categories (id, slug, label, icon, sort_order)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (slug) DO UPDATE SET
			label = EXCLUDED.label,
			icon = EXCLUDED.icon,
			sort_order = EXCLUDED.sort_order
	`, cat.ID, cat.Slug, cat.Label, cat.Icon, cat.SortOrder)
	return err
}
