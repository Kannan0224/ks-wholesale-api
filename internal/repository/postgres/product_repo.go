package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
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

const productSelectCols = `id, sku, name_en, name_ta, brand, category, category_id, pack_unit, unit_size, mrp, selling_price, wholesale_rate, discount_type, discount_value, discount_percent, label_text, label_color, image_url, stock_qty, in_stock, featured, description, gst_slab, hsn, variants, created_at, updated_at`

func scanProduct(row pgx.Row) (models.Product, error) {
	var p models.Product
	var categoryID sql.NullString
	var variantsRaw []byte
	err := row.Scan(
		&p.ID, &p.SKU, &p.NameEn, &p.NameTa, &p.Brand, &p.Category, &categoryID,
		&p.PackUnit, &p.UnitSize, &p.MRP, &p.SellingPrice, &p.WholesaleRate,
		&p.DiscountType, &p.DiscountValue, &p.DiscountPercent, &p.LabelText, &p.LabelColor,
		&p.ImageURL, &p.StockQty, &p.InStock, &p.Featured, &p.Description, &p.GSTSlab, &p.HSN,
		&variantsRaw, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return models.Product{}, mapErr(err)
	}
	p.CategoryID = fromNullStr(categoryID)
	if len(variantsRaw) > 0 {
		_ = json.Unmarshal(variantsRaw, &p.Variants)
	}
	return p, nil
}

func marshalVariants(variants []models.ProductVariant) ([]byte, error) {
	if len(variants) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(variants)
}

func ensureVariantIdentities(product *models.Product) {
	for i := range product.Variants {
		if strings.TrimSpace(product.Variants[i].ID) == "" {
			product.Variants[i].ID = newID("var")
		}
		if strings.TrimSpace(product.Variants[i].SKU) == "" {
			product.Variants[i].SKU = fmt.Sprintf("%s-V%d", product.SKU, i+1)
		}
	}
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
	ensureVariantIdentities(&product)
	product.ApplyPricing()

	variantsJSON, err := marshalVariants(product.Variants)
	if err != nil {
		return models.Product{}, err
	}
	catID := r.resolveCategoryID(ctx, product.CategoryID)

	_, err = r.pool.Exec(ctx, `
		INSERT INTO products (
			id, sku, name_en, name_ta, brand, category, category_id, pack_unit, unit_size,
			mrp, selling_price, wholesale_rate, discount_type, discount_value, discount_percent,
			label_text, label_color, image_url, stock_qty, in_stock, featured, description,
			gst_slab, hsn, variants, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25::jsonb, $26, $27)
	`,
		product.ID, product.SKU, product.NameEn, product.NameTa, product.Brand, product.Category, catID,
		product.PackUnit, product.UnitSize, product.MRP, product.SellingPrice, product.WholesaleRate,
		product.DiscountType, product.DiscountValue, product.DiscountPercent, product.LabelText, product.LabelColor,
		product.ImageURL, product.StockQty, product.InStock, product.Featured, product.Description,
		product.GSTSlab, product.HSN, string(variantsJSON), product.CreatedAt, product.UpdatedAt,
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
	ensureVariantIdentities(&product)
	product.ApplyPricing()

	variantsJSON, err := marshalVariants(product.Variants)
	if err != nil {
		return models.Product{}, err
	}
	catID := r.resolveCategoryID(ctx, product.CategoryID)

	tag, err := r.pool.Exec(ctx, `
		UPDATE products
		SET sku = $2, name_en = $3, name_ta = $4, brand = $5, category = $6, category_id = $7,
		    pack_unit = $8, unit_size = $9, mrp = $10, selling_price = $11, wholesale_rate = $12,
		    discount_type = $13, discount_value = $14, discount_percent = $15,
		    label_text = $16, label_color = $17, image_url = $18, stock_qty = $19,
		    in_stock = $20, featured = $21, description = $22, gst_slab = $23, hsn = $24,
		    variants = $25::jsonb, updated_at = $26
		WHERE id = $1
	`,
		product.ID, product.SKU, product.NameEn, product.NameTa, product.Brand, product.Category, catID,
		product.PackUnit, product.UnitSize, product.MRP, product.SellingPrice, product.WholesaleRate,
		product.DiscountType, product.DiscountValue, product.DiscountPercent, product.LabelText, product.LabelColor,
		product.ImageURL, product.StockQty, product.InStock, product.Featured, product.Description,
		product.GSTSlab, product.HSN, string(variantsJSON), product.UpdatedAt,
	)
	if err != nil {
		return models.Product{}, err
	}
	if tag.RowsAffected() == 0 {
		return models.Product{}, repository.ErrNotFound
	}
	return product, nil
}

func (r *ProductRepo) Delete(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tag, err := r.pool.Exec(ctx, `DELETE FROM products WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return repository.ErrNotFound
	}
	return nil
}

// ReserveStock atomically decrements stock_qty when sufficient inventory exists.
func (r *ProductRepo) ReserveStock(id string, qty int) (models.Product, error) {
	return r.ReserveVariantStock(id, "", qty)
}

// ReleaseStock restores previously reserved stock_qty on order rollback.
func (r *ProductRepo) ReleaseStock(id string, qty int) error {
	return r.ReleaseVariantStock(id, "", qty)
}

// ReserveVariantStock atomically decrements stock for a specific pack variant (or default/base product when variantID is empty).
func (r *ProductRepo) ReserveVariantStock(id, variantID string, qty int) (models.Product, error) {
	if qty <= 0 {
		return models.Product{}, repository.ErrInvalidAmount
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return models.Product{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	p, err := scanProduct(tx.QueryRow(ctx, `SELECT `+productSelectCols+` FROM products WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return models.Product{}, err
	}

	if len(p.Variants) == 0 {
		if variantID != "" {
			return models.Product{}, repository.ErrNotFound
		}
		if p.StockQty < qty {
			return models.Product{}, repository.ErrInsufficientStock
		}
		p.StockQty -= qty
		p.InStock = p.StockQty > 0
		p.UpdatedAt = time.Now().UTC()
		if _, err := tx.Exec(ctx, `
			UPDATE products SET stock_qty = $2, in_stock = $3, updated_at = $4 WHERE id = $1
		`, p.ID, p.StockQty, p.InStock, p.UpdatedAt); err != nil {
			return models.Product{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return models.Product{}, err
		}
		return p, nil
	}

	targetIdx := findVariantIndex(p.Variants, variantID)
	if targetIdx == -1 {
		return models.Product{}, repository.ErrNotFound
	}
	if p.Variants[targetIdx].StockQty < qty {
		return models.Product{}, repository.ErrInsufficientStock
	}
	p.Variants[targetIdx].StockQty -= qty
	p.Variants[targetIdx].InStock = p.Variants[targetIdx].StockQty > 0
	p.ApplyPricing()
	p.UpdatedAt = time.Now().UTC()

	variantsJSON, err := marshalVariants(p.Variants)
	if err != nil {
		return models.Product{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products SET variants = $2::jsonb, stock_qty = $3, in_stock = $4, updated_at = $5 WHERE id = $1
	`, p.ID, string(variantsJSON), p.StockQty, p.InStock, p.UpdatedAt); err != nil {
		return models.Product{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return models.Product{}, err
	}
	return p, nil
}

// ReleaseVariantStock restores previously reserved stock for a specific pack variant (or base product).
func (r *ProductRepo) ReleaseVariantStock(id, variantID string, qty int) error {
	if qty <= 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	p, err := scanProduct(tx.QueryRow(ctx, `SELECT `+productSelectCols+` FROM products WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return err
	}

	if len(p.Variants) == 0 {
		p.StockQty += qty
		p.InStock = p.StockQty > 0
		p.UpdatedAt = time.Now().UTC()
		if _, err := tx.Exec(ctx, `
			UPDATE products SET stock_qty = $2, in_stock = $3, updated_at = $4 WHERE id = $1
		`, p.ID, p.StockQty, p.InStock, p.UpdatedAt); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

	targetIdx := findVariantIndex(p.Variants, variantID)
	if targetIdx == -1 {
		return repository.ErrNotFound
	}
	p.Variants[targetIdx].StockQty += qty
	p.Variants[targetIdx].InStock = p.Variants[targetIdx].StockQty > 0
	p.ApplyPricing()
	p.UpdatedAt = time.Now().UTC()

	variantsJSON, err := marshalVariants(p.Variants)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products SET variants = $2::jsonb, stock_qty = $3, in_stock = $4, updated_at = $5 WHERE id = $1
	`, p.ID, string(variantsJSON), p.StockQty, p.InStock, p.UpdatedAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func findVariantIndex(variants []models.ProductVariant, variantID string) int {
	if len(variants) == 0 {
		return -1
	}
	if variantID == "" {
		for i, v := range variants {
			if v.IsDefault {
				return i
			}
		}
		return 0
	}
	for i, v := range variants {
		if v.ID == variantID {
			return i
		}
	}
	return -1
}
