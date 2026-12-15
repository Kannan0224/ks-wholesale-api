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

type OrderRepo struct {
	pool *pgxpool.Pool
}

func NewOrderRepo(pool *pgxpool.Pool) *OrderRepo {
	return &OrderRepo{pool: pool}
}

const orderSelectCols = `id, order_no, user_id, merchant_id, buyer_name, buyer_phone, buyer_type, item_count, subtotal, discount_total, total, payment_mode, status, delivery_address, dispatch_slot, month_key, created_at, updated_at`

func scanOrder(row pgx.Row) (models.Order, error) {
	var o models.Order
	var userID, merchantID sql.NullString
	var addrRaw []byte

	err := row.Scan(
		&o.ID, &o.OrderNo, &userID, &merchantID, &o.BuyerName, &o.BuyerPhone, &o.BuyerType,
		&o.ItemCount, &o.Subtotal, &o.DiscountTotal, &o.Total, &o.PaymentMode, &o.Status,
		&addrRaw, &o.DispatchSlot, &o.MonthKey, &o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		return models.Order{}, mapErr(err)
	}
	o.UserID = fromNullStr(userID)
	o.MerchantID = fromNullStr(merchantID)
	o.Items = make([]models.OrderItem, 0)
	if len(addrRaw) > 0 {
		_ = json.Unmarshal(addrRaw, &o.DeliveryAddress)
	}
	return o, nil
}

func (r *OrderRepo) loadItemsForOrders(ctx context.Context, orders []models.Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]string, len(orders))
	idxMap := make(map[string]int, len(orders))
	for i, o := range orders {
		ids[i] = o.ID
		idxMap[o.ID] = i
	}

	rows, err := r.pool.Query(ctx, `
		SELECT order_id, product_id, variant_id, sku, name_en, image_url, pack_unit, qty, mrp, unit_price, line_total
		FROM order_items
		WHERE order_id = ANY($1)
		ORDER BY id ASC
	`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var orderID string
		var prodID sql.NullString
		var it models.OrderItem
		if err := rows.Scan(&orderID, &prodID, &it.VariantID, &it.SKU, &it.NameEn, &it.ImageURL, &it.PackUnit, &it.Qty, &it.MRP, &it.UnitPrice, &it.LineTotal); err != nil {
			return err
		}
		it.ProductID = fromNullStr(prodID)
		if idx, ok := idxMap[orderID]; ok {
			orders[idx].Items = append(orders[idx].Items, it)
		}
	}
	return rows.Err()
}

func (r *OrderRepo) List(filter repository.OrderFilter) ([]models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var clauses []string
	var args []any

	if filter.UserID != "" {
		args = append(args, filter.UserID)
		clauses = append(clauses, fmt.Sprintf("user_id = $%d", len(args)))
	}
	if month := strings.TrimSpace(filter.Month); month != "" && month != "all" {
		args = append(args, month)
		clauses = append(clauses, fmt.Sprintf("month_key = $%d", len(args)))
	}
	if buyerType := strings.ToLower(strings.TrimSpace(filter.BuyerType)); buyerType != "" && buyerType != "all" {
		args = append(args, buyerType)
		clauses = append(clauses, fmt.Sprintf("buyer_type = $%d", len(args)))
	}
	if status := strings.ToLower(strings.TrimSpace(filter.Status)); status != "" && status != "all" {
		if status == "active" {
			args = append(args, string(models.OrderDelivered), string(models.OrderCancelled))
			n := len(args)
			clauses = append(clauses, fmt.Sprintf("status NOT IN ($%d, $%d)", n-1, n))
		} else {
			args = append(args, status)
			clauses = append(clauses, fmt.Sprintf("status = $%d", len(args)))
		}
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		args = append(args, "%"+search+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf("(order_no ILIKE $%d OR buyer_name ILIKE $%d OR buyer_phone ILIKE $%d)", n, n, n))
	}

	query := `SELECT ` + orderSelectCols + ` FROM orders`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += ` ORDER BY created_at DESC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.Order, 0)
	for rows.Next() {
		o, scanErr := scanOrder(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.loadItemsForOrders(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *OrderRepo) FindByID(id string) (models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	o, err := scanOrder(r.pool.QueryRow(ctx, `SELECT `+orderSelectCols+` FROM orders WHERE id = $1`, id))
	if err != nil {
		return models.Order{}, err
	}
	list := []models.Order{o}
	if err := r.loadItemsForOrders(ctx, list); err != nil {
		return models.Order{}, err
	}
	return list[0], nil
}

func (r *OrderRepo) Create(order models.Order) (models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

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
	addrJSON, err := json.Marshal(order.DeliveryAddress)
	if err != nil {
		return models.Order{}, err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return models.Order{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		INSERT INTO orders (
			id, order_no, user_id, merchant_id, buyer_name, buyer_phone, buyer_type,
			item_count, subtotal, discount_total, total, payment_mode, status,
			delivery_address, dispatch_slot, month_key, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14::jsonb, $15, $16, $17, $18)
	`,
		order.ID, order.OrderNo, nullableStr(order.UserID), nullableStr(order.MerchantID),
		order.BuyerName, order.BuyerPhone, order.BuyerType, order.ItemCount,
		order.Subtotal, order.DiscountTotal, order.Total, order.PaymentMode, order.Status,
		string(addrJSON), order.DispatchSlot, order.MonthKey, order.CreatedAt, order.UpdatedAt,
	)
	if err != nil {
		return models.Order{}, err
	}

	for _, it := range order.Items {
		_, err = tx.Exec(ctx, `
			INSERT INTO order_items (order_id, product_id, variant_id, sku, name_en, image_url, pack_unit, qty, mrp, unit_price, line_total)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		`,
			order.ID, nullableStr(it.ProductID), it.VariantID, it.SKU, it.NameEn, it.ImageURL,
			it.PackUnit, it.Qty, it.MRP, it.UnitPrice, it.LineTotal,
		)
		if err != nil {
			return models.Order{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return models.Order{}, err
	}
	return order, nil
}

func (r *OrderRepo) UpdateStatus(id string, status models.OrderStatus) (models.Order, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	o, err := scanOrder(r.pool.QueryRow(ctx, `
		UPDATE orders
		SET status = $2, updated_at = NOW()
		WHERE id = $1
		RETURNING `+orderSelectCols,
		id, status,
	))
	if err != nil {
		return models.Order{}, err
	}
	list := []models.Order{o}
	if err := r.loadItemsForOrders(ctx, list); err != nil {
		return models.Order{}, err
	}
	return list[0], nil
}
