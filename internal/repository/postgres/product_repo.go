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

type ProductRepo struct {
	pool *pgxpool.Pool
}

func NewProductRepo(pool *pgxpool.Pool) *ProductRepo {
	return &ProductRepo{pool: pool}
}

const productSelectCols = `id, sku, name_en, name_ta, brand, category, category_id, pack_unit, unit_size, mrp, selling_price, wholesale_rate, discount_type, discount_value, discount_percent, label_text, label_color, image_url, stock_qty, in_stock, featured, description, gst_slab, hsn, created_at, updated_at`

func scanProduct(row pgx.Row) (models.Product, error) {
	var p models.Product
	var categoryID sql.NullString
	err := row.Scan(
		&p.ID, &p.SKU, &p.NameEn, &p.NameTa, &p.Brand, &p.Category, &categoryID,
		&p.PackUnit, &p.UnitSize, &p.MRP, &p.SellingPrice, &p.WholesaleRate,
		&p.DiscountType, &p.DiscountValue, &p.DiscountPercent, &p.LabelText, &p.LabelColor,
		&p.ImageURL, &p.StockQty, &p.InStock, &p.Featured, &p.Description, &p.GSTSlab, &p.HSN,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return models.Product{}, mapErr(err)
	}
	p.CategoryID = fromNullStr(categoryID)
	return p, nil
}

func (r *ProductRepo) resolveCategoryID(ctx context.Context, categoryID string) sql.NullString {
	if categoryID == "" {
		return sql.NullString{}
	}
	var exists string
	err := r.pool.QueryRow(ctx, `SELECT id FROM categories WHERE id = $1 OR slug = $1 LIMIT 1`, categoryID).Scan(&exists)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: exists, Valid: true}
}

func (r *ProductRepo) List(filter repository.ProductFilter) ([]models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var clauses []string
	var args []any

	if filter.InStockOnly {
		clauses = append(clauses, "in_stock = TRUE")
	}
	if filter.Featured {
		clauses = append(clauses, "featured = TRUE")
	}

	cat := strings.TrimSpace(filter.Category)
	catLower := strings.ToLower(cat)
	if cat != "" && catLower != "all" && catLower != "all items" && catLower != "all staples" {
		args = append(args, cat)
		n := len(args)
		clauses = append(clauses, fmt.Sprintf("(LOWER(category) = LOWER($%d) OR LOWER(COALESCE(category_id, '')) = LOWER($%d))", n, n))
	}

	if search := strings.TrimSpace(filter.Search); search != "" {
		args = append(args, "%"+search+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf("(name_en ILIKE $%d OR name_ta ILIKE $%d OR brand ILIKE $%d OR sku ILIKE $%d OR category ILIKE $%d)", n, n, n, n, n))
	}

	orderBy := "updated_at DESC"
	switch filter.SortBy {
	case "price-asc":
		orderBy = "selling_price ASC"
	case "price-desc":
		orderBy = "selling_price DESC"
	case "discount":
		orderBy = "discount_percent DESC"
	}

	query := `SELECT ` + productSelectCols + ` FROM products`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY " + orderBy

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.Product, 0)
	for rows.Next() {
		p, scanErr := scanProduct(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *ProductRepo) FindByID(id string) (models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanProduct(r.pool.QueryRow(ctx, `SELECT `+productSelectCols+` FROM products WHERE id = $1`, id))
}

func (r *ProductRepo) Create(product models.Product) (models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	now := time.Now().UTC()
	if product.ID == "" {
		product.ID = newID("prod")
	}
	if product.SKU == "" {
		product.SKU = "KS-" + strings.ToUpper(strings.TrimPrefix(product.ID, "prod-"))
	}
	if product.CreatedAt.IsZero() {
		product.CreatedAt = now
	}
	product.UpdatedAt = now
	product.ApplyPricing()

	catID := r.resolveCategoryID(ctx, product.CategoryID)

	_, err := r.pool.Exec(ctx, `
		INSERT INTO products (
			id, sku, name_en, name_ta, brand, category, category_id, pack_unit, unit_size,
			mrp, selling_price, wholesale_rate, discount_type, discount_value, discount_percent,
			label_text, label_color, image_url, stock_qty, in_stock, featured, description,
			gst_slab, hsn, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26)
	`,
		product.ID, product.SKU, product.NameEn, product.NameTa, product.Brand, product.Category, catID,
		product.PackUnit, product.UnitSize, product.MRP, product.SellingPrice, product.WholesaleRate,
		product.DiscountType, product.DiscountValue, product.DiscountPercent, product.LabelText, product.LabelColor,
		product.ImageURL, product.StockQty, product.InStock, product.Featured, product.Description,
		product.GSTSlab, product.HSN, product.CreatedAt, product.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return models.Product{}, repository.ErrAlreadyExists
		}
		return models.Product{}, err
	}
	return product, nil
}

func (r *ProductRepo) Update(product models.Product) (models.Product, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	existing, err := r.FindByID(product.ID)
	if err != nil {
		return models.Product{}, err
	}
	product.CreatedAt = existing.CreatedAt
	product.UpdatedAt = time.Now().UTC()
	product.ApplyPricing()

	catID := r.resolveCategoryID(ctx, product.CategoryID)

	tag, err := r.pool.Exec(ctx, `
		UPDATE products
		SET sku = $2, name_en = $3, name_ta = $4, brand = $5, category = $6, category_id = $7,
		    pack_unit = $8, unit_size = $9, mrp = $10, selling_price = $11, wholesale_rate = $12,
		    discount_type = $13, discount_value = $14, discount_percent = $15,
		    label_text = $16, label_color = $17, image_url = $18, stock_qty = $19,
		    in_stock = $20, featured = $21, description = $22, gst_slab = $23, hsn = $24,
		    updated_at = $25
		WHERE id = $1
	`,
		product.ID, product.SKU, product.NameEn, product.NameTa, product.Brand, product.Category, catID,
		product.PackUnit, product.UnitSize, product.MRP, product.SellingPrice, product.WholesaleRate,
		product.DiscountType, product.DiscountValue, product.DiscountPercent, product.LabelText, product.LabelColor,
		product.ImageURL, product.StockQty, product.InStock, product.Featured, product.Description,
		product.GSTSlab, product.HSN, product.UpdatedAt,
	)
	if err != nil {
		return models.Product{}, err
	}
	if tag.RowsAffected() == 0 {
		return models.Product{}, repository.ErrNotFound
	}
	return product, nil
}

// ReserveStock atomically decrements stock_qty when sufficient inventory exists.
func (r *ProductRepo) ReserveStock(id string, qty int) (models.Product, error) {
	if qty <= 0 {
		return models.Product{}, repository.ErrInvalidAmount
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	updated, err := scanProduct(r.pool.QueryRow(ctx, `
		UPDATE products
		SET stock_qty = stock_qty - $2,
		    in_stock = (stock_qty - $2) > 0,
		    updated_at = NOW()
		WHERE id = $1 AND stock_qty >= $2
		RETURNING `+productSelectCols,
		id, qty,
	))
	if err != nil {
		if err == repository.ErrNotFound {
			if _, findErr := r.FindByID(id); findErr != nil {
				return models.Product{}, findErr
			}
			return models.Product{}, repository.ErrInsufficientStock
		}
		return models.Product{}, err
	}
	return updated, nil
}

// ReleaseStock restores previously reserved stock_qty on order rollback.
func (r *ProductRepo) ReleaseStock(id string, qty int) error {
	if qty <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		UPDATE products
		SET stock_qty = stock_qty + $2,
		    in_stock = TRUE,
		    updated_at = NOW()
		WHERE id = $1
	`, id, qty)
	return err
}
