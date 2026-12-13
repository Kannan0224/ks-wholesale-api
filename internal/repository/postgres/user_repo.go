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

type UserRepo struct {
	pool *pgxpool.Pool
}

func NewUserRepo(pool *pgxpool.Pool) *UserRepo {
	return &UserRepo{pool: pool}
}

func scanUser(row pgx.Row) (models.User, error) {
	var u models.User
	var merchantID sql.NullString
	err := row.Scan(
		&u.ID, &u.Name, &u.Phone, &u.Email, &u.EmailVerified, &u.PasswordHash, &u.Role, &u.AccountType,
		&merchantID, &u.Address, &u.City, &u.State, &u.Country, &u.Pincode,
		&u.Language, &u.WhatsappAlerts, &u.CreatedAt,
	)
	if err != nil {
		return models.User{}, mapErr(err)
	}
	u.MerchantID = fromNullStr(merchantID)
	u.HasPassword = u.PasswordHash != ""
	return u, nil
}

const userSelectCols = `id, name, phone, email, email_verified, password_hash, role, account_type, merchant_id, address, city, state, country, pincode, language, whatsapp_alerts, created_at`

func (r *UserRepo) List(search string) ([]models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	query := fmt.Sprintf(`SELECT %s FROM users WHERE role <> $1`, userSelectCols)
	args := []any{models.RoleAdmin}

	if s := strings.TrimSpace(search); s != "" {
		like := "%" + s + "%"
		args = append(args, like)
		query += fmt.Sprintf(` AND (name ILIKE $%d OR phone ILIKE $%d OR city ILIKE $%d)`, len(args), len(args), len(args))
	}
	query += ` ORDER BY created_at DESC LIMIT 100`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]models.User, 0)
	for rows.Next() {
		u, scanErr := scanUser(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *UserRepo) FindByID(id string) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanUser(r.pool.QueryRow(ctx, `SELECT `+userSelectCols+` FROM users WHERE id = $1`, id))
}

func (r *UserRepo) FindByPhone(phone string) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	return scanUser(r.pool.QueryRow(ctx, `SELECT `+userSelectCols+` FROM users WHERE phone = $1`, phone))
}

func (r *UserRepo) FindByEmail(email string) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	clean := strings.TrimSpace(email)
	if clean == "" {
		return models.User{}, repository.ErrNotFound
	}
	return scanUser(r.pool.QueryRow(ctx, `SELECT `+userSelectCols+` FROM users WHERE LOWER(email) = LOWER($1) AND email <> ''`, clean))
}

func (r *UserRepo) Create(user models.User) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	if user.ID == "" {
		user.ID = newID("usr")
	}
	if user.CreatedAt.IsZero() {
		user.CreatedAt = time.Now().UTC()
	}
	if user.Language == "" {
		user.Language = "en"
	}

	_, err := r.pool.Exec(ctx, `
		INSERT INTO users (id, name, phone, email, email_verified, password_hash, role, account_type, merchant_id, address, city, state, country, pincode, language, whatsapp_alerts, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
	`,
		user.ID, user.Name, user.Phone, strings.TrimSpace(user.Email), user.EmailVerified, user.PasswordHash, user.Role, user.AccountType,
		nullableStr(user.MerchantID), user.Address, user.City, user.State, user.Country, user.Pincode,
		user.Language, user.WhatsappAlerts, user.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return models.User{}, repository.ErrAlreadyExists
		}
		return models.User{}, err
	}
	user.HasPassword = user.PasswordHash != ""
	return user, nil
}

func (r *UserRepo) Update(user models.User) (models.User, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tag, err := r.pool.Exec(ctx, `
		UPDATE users
		SET name = $2, email = $3, role = $4, account_type = $5, merchant_id = $6,
		    address = $7, city = $8, state = $9, country = $10, pincode = $11,
		    language = $12, whatsapp_alerts = $13
		WHERE id = $1
	`,
		user.ID, user.Name, user.Email, user.Role, user.AccountType, nullableStr(user.MerchantID),
		user.Address, user.City, user.State, user.Country, user.Pincode,
		user.Language, user.WhatsappAlerts,
	)
	if err != nil {
		return models.User{}, err
	}
	if tag.RowsAffected() == 0 {
		return models.User{}, repository.ErrNotFound
	}
	user.HasPassword = user.PasswordHash != ""
	return user, nil
}

func (r *UserRepo) UpdatePassword(userID, passwordHash string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tag, err := r.pool.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, userID, passwordHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return repository.ErrNotFound
	}
	return nil
}

func (r *UserRepo) SaveOTP(phone, code string, expiresAt time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, _ = r.pool.Exec(ctx, `DELETE FROM otp_codes WHERE expires_at <= NOW()`)
	_, err := r.pool.Exec(ctx, `
		INSERT INTO otp_codes (phone, code, expires_at, attempts)
		VALUES ($1, $2, $3, 0)
		ON CONFLICT (phone) DO UPDATE SET
			code = EXCLUDED.code,
			expires_at = EXCLUDED.expires_at,
			attempts = 0
	`, phone, code, expiresAt)
	return err
}

func (r *UserRepo) GetOTP(phone string) (repository.OTPRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var rec repository.OTPRecord
	err := r.pool.QueryRow(ctx, `
		SELECT phone, code, expires_at, attempts
		FROM otp_codes
		WHERE phone = $1
	`, phone).Scan(&rec.Phone, &rec.Code, &rec.ExpiresAt, &rec.Attempts)
	if err != nil {
		return repository.OTPRecord{}, mapErr(err)
	}
	return rec, nil
}

func (r *UserRepo) ClaimOTPAttempt(phone string, maxAttempts int) (repository.OTPRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var rec repository.OTPRecord
	err := r.pool.QueryRow(ctx, `
		UPDATE otp_codes
		SET attempts = attempts + 1
		WHERE phone = $1 AND attempts < $2 AND expires_at > NOW()
		RETURNING phone, code, expires_at, attempts
	`, phone, maxAttempts).Scan(&rec.Phone, &rec.Code, &rec.ExpiresAt, &rec.Attempts)
	if err != nil {
		if mapErr(err) == repository.ErrNotFound {
			_, _ = r.pool.Exec(ctx, `DELETE FROM otp_codes WHERE phone = $1`, phone)
			return repository.OTPRecord{}, repository.ErrNotFound
		}
		return repository.OTPRecord{}, err
	}
	return rec, nil
}

func (r *UserRepo) DeleteOTP(phone string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `DELETE FROM otp_codes WHERE phone = $1`, phone)
	return err
}
