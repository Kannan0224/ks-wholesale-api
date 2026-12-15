package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"ks-wholesale-api/internal/repository"
)

type RefreshTokenRepo struct {
	pool *pgxpool.Pool
}

func NewRefreshTokenRepo(pool *pgxpool.Pool) *RefreshTokenRepo {
	return &RefreshTokenRepo{pool: pool}
}

func (r *RefreshTokenRepo) Create(rec repository.RefreshTokenRecord) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	if rec.ID == "" {
		rec.ID = newID("rt")
	}
	if rec.FamilyID == "" {
		rec.FamilyID = newID("rtf")
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}

	// Best-effort opportunistic purge of long-expired tokens for this user to keep the table trim.
	_, _ = r.pool.Exec(ctx, `DELETE FROM refresh_tokens WHERE user_id = $1 AND expires_at < NOW() - INTERVAL '7 days'`, rec.UserID)

	_, err := r.pool.Exec(ctx, `
		INSERT INTO refresh_tokens (id, user_id, family_id, token_hash, expires_at, revoked_at, replaced_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, rec.ID, rec.UserID, rec.FamilyID, rec.TokenHash, rec.ExpiresAt.UTC(), rec.RevokedAt, rec.ReplacedBy, rec.CreatedAt.UTC())
	if err != nil {
		if isUniqueViolation(err) {
			return repository.ErrAlreadyExists
		}
		return err
	}
	return nil
}

func (r *RefreshTokenRepo) FindByTokenHash(tokenHash string) (repository.RefreshTokenRecord, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var rec repository.RefreshTokenRecord
	var revokedAt sql.NullTime
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, family_id, token_hash, expires_at, revoked_at, replaced_by, created_at
		FROM refresh_tokens
		WHERE token_hash = $1
	`, tokenHash).Scan(
		&rec.ID,
		&rec.UserID,
		&rec.FamilyID,
		&rec.TokenHash,
		&rec.ExpiresAt,
		&revokedAt,
		&rec.ReplacedBy,
		&rec.CreatedAt,
	)
	if err != nil {
		return repository.RefreshTokenRecord{}, mapErr(err)
	}
	if revokedAt.Valid {
		t := revokedAt.Time
		rec.RevokedAt = &t
	}
	return rec, nil
}

func (r *RefreshTokenRepo) Rotate(oldID string, replacement repository.RefreshTokenRecord) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	if replacement.ID == "" {
		replacement.ID = newID("rt")
	}
	if replacement.CreatedAt.IsZero() {
		replacement.CreatedAt = time.Now().UTC()
	}

	tag, err := tx.Exec(ctx, `
		UPDATE refresh_tokens
		SET revoked_at = NOW(), replaced_by = $2
		WHERE id = $1 AND revoked_at IS NULL AND expires_at > NOW()
	`, oldID, replacement.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return repository.ErrNotFound
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO refresh_tokens (id, user_id, family_id, token_hash, expires_at, revoked_at, replaced_by, created_at)
		VALUES ($1, $2, $3, $4, $5, NULL, '', $6)
	`, replacement.ID, replacement.UserID, replacement.FamilyID, replacement.TokenHash, replacement.ExpiresAt.UTC(), replacement.CreatedAt.UTC())
	if err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	tx = nil
	return nil
}

func (r *RefreshTokenRepo) RevokeFamily(familyID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = COALESCE(revoked_at, NOW())
		WHERE family_id = $1 AND revoked_at IS NULL
	`, familyID)
	return err
}

func (r *RefreshTokenRepo) RevokeAllForUser(userID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = COALESCE(revoked_at, NOW())
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID)
	return err
}

var _ = errors.Is
