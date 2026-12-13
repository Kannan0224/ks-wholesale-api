package postgres

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/models"
	"ks-wholesale-api/internal/repository"
)

type MerchantRepo struct {
	pool *pgxpool.Pool
}

func NewMerchantRepo(pool *pgxpool.Pool) *MerchantRepo {
	return &MerchantRepo{pool: pool}
}

const merchantSelectCols = `id, business_name, owner_name, phone, city, credit_limit, outstanding_debt, status, notes, created_at, updated_at`

func scanMerchant(row pgx.Row) (models.Merchant, error) {
	var m models.Merchant
	err := row.Scan(
		&m.ID, &m.BusinessName, &m.OwnerName, &m.Phone, &m.City,
		&m.CreditLimit, &m.OutstandingDebt, &m.Status, &m.Notes,
		&m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return models.Merchant{}, mapErr(err)
	}
	return m, nil
}

func (r *MerchantRepo) List(filter repository.MerchantFilter) ([]models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var clauses []string
	var args []any

	status := strings.ToLower(strings.TrimSpace(filter.Status))
	if status != "" && status != "all" {
		args = append(args, status)
		clauses = append(clauses, fmt.Sprintf("status = $%d", len(args)))
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		args = append(args, "%"+search+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf("(business_name ILIKE $%d OR owner_name ILIKE $%d OR phone ILIKE $%d OR city ILIKE $%d)", n, n, n, n))
	}

	query := `SELECT ` + merchantSelectCols + ` FROM merchants`
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += ` ORDER BY updated_at DESC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.Merchant, 0)
	for rows.Next() {
		m, scanErr := scanMerchant(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *MerchantRepo) FindByID(id string) (models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanMerchant(r.pool.QueryRow(ctx, `SELECT `+merchantSelectCols+` FROM merchants WHERE id = $1`, id))
}

func (r *MerchantRepo) FindByPhone(phone string) (models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanMerchant(r.pool.QueryRow(ctx, `SELECT `+merchantSelectCols+` FROM merchants WHERE phone = $1`, phone))
}

func (r *MerchantRepo) CreateWithOpeningDebt(merchant models.Merchant, openingDebt float64, note, createdBy string) (models.Merchant, error) {
	if openingDebt < 0 {
		return models.Merchant{}, repository.ErrInvalidAmount
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return models.Merchant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	if merchant.ID == "" {
		merchant.ID = newID("merch")
	}
	if merchant.Status == "" {
		merchant.Status = models.MerchantActive
	}
	merchant.OutstandingDebt = math.Round(openingDebt*100) / 100
	if merchant.CreatedAt.IsZero() {
		merchant.CreatedAt = now
	}
	merchant.UpdatedAt = now

	_, err = tx.Exec(ctx, `
		INSERT INTO merchants (id, business_name, owner_name, phone, city, credit_limit, outstanding_debt, status, notes, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`,
		merchant.ID, merchant.BusinessName, merchant.OwnerName, merchant.Phone, merchant.City,
		merchant.CreditLimit, merchant.OutstandingDebt, merchant.Status, merchant.Notes,
		merchant.CreatedAt, merchant.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return models.Merchant{}, repository.ErrAlreadyExists
		}
		return models.Merchant{}, err
	}

	if merchant.OutstandingDebt > 0 {
		if note == "" {
			note = "Opening debt recorded by Admin"
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO merchant_ledgers (id, merchant_id, type, amount, balance_after, note, created_by, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`,
			newID("ldg"), merchant.ID, models.LedgerOpening,
			merchant.OutstandingDebt, merchant.OutstandingDebt, note, createdBy, now,
		)
		if err != nil {
			return models.Merchant{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return models.Merchant{}, err
	}
	return merchant, nil
}

func (r *MerchantRepo) Update(merchant models.Merchant) (models.Merchant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	merchant.UpdatedAt = time.Now().UTC()
	return scanMerchant(r.pool.QueryRow(ctx, `
		UPDATE merchants
		SET business_name = $2, owner_name = $3, phone = $4, city = $5,
		    credit_limit = $6, outstanding_debt = $7, status = $8, notes = $9, updated_at = $10
		WHERE id = $1
		RETURNING `+merchantSelectCols,
		merchant.ID, merchant.BusinessName, merchant.OwnerName, merchant.Phone, merchant.City,
		merchant.CreditLimit, merchant.OutstandingDebt, merchant.Status, merchant.Notes, merchant.UpdatedAt,
	))
}

func (r *MerchantRepo) ListLedger(merchantID string) ([]models.MerchantLedgerEntry, error) {
	if _, err := r.FindByID(merchantID); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rows, err := r.pool.Query(ctx, `
		SELECT id, merchant_id, type, amount, balance_after, note, created_by, created_at
		FROM merchant_ledgers
		WHERE merchant_id = $1
		ORDER BY created_at DESC
	`, merchantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.MerchantLedgerEntry, 0)
	for rows.Next() {
		var e models.MerchantLedgerEntry
		if err := rows.Scan(&e.ID, &e.MerchantID, &e.Type, &e.Amount, &e.BalanceAfter, &e.Note, &e.CreatedBy, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RecordLedgerEntry updates outstanding_debt and appends an audit ledger entry atomically under row lock.
func (r *MerchantRepo) RecordLedgerEntry(merchantID string, entryType models.LedgerEntryType, amount float64, note, createdBy string) (models.Merchant, models.MerchantLedgerEntry, error) {
	amount = math.Round(amount*100) / 100
	if amount <= 0 {
		return models.Merchant{}, models.MerchantLedgerEntry{}, repository.ErrInvalidAmount
	}

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	m, err := scanMerchant(tx.QueryRow(ctx, `
		SELECT `+merchantSelectCols+`
		FROM merchants
		WHERE id = $1
		FOR UPDATE
	`, merchantID))
	if err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}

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

	if _, err := tx.Exec(ctx, `
		UPDATE merchants
		SET outstanding_debt = $2, updated_at = $3
		WHERE id = $1
	`, merchantID, m.OutstandingDebt, now); err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}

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

	if _, err := tx.Exec(ctx, `
		INSERT INTO merchant_ledgers (id, merchant_id, type, amount, balance_after, note, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, entry.ID, entry.MerchantID, entry.Type, entry.Amount, entry.BalanceAfter, entry.Note, entry.CreatedBy, entry.CreatedAt); err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return models.Merchant{}, models.MerchantLedgerEntry{}, err
	}
	return m, entry, nil
}
