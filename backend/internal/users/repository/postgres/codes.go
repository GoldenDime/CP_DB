package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// LockCode сериализует проверку, погашение и перевыпуск кода для одного назначения.
func (t transaction) LockCode(ctx context.Context, key users.CodeKey) (users.Code, error) {
	var v users.Code
	const query = `
		SELECT
		    code_mac,
		    issued_at,
		    expires_at,
		    consumed_at,
		    code_failures,
		    window_failures,
		    failure_window_start,
		    failure_window_end
		FROM auth_codes
		WHERE email = $1
		    AND purpose = $2
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, key.Email, key.Purpose).Scan(
		&v.MAC, &v.Issued, &v.Expires, &v.Consumed,
		&v.Failures, &v.WindowFailures, &v.WindowStart, &v.WindowEnd,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, queryError(err)
	}

	return v, err
}

// CreateCode возвращает false, если код уже выпускали и нужно проверить интервал.
func (t transaction) CreateCode(ctx context.Context, key users.CodeKey, v users.Code) (bool, error) {
	const query = `
		INSERT INTO auth_codes(email, purpose, code_mac, issued_at, expires_at)
		    VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (email, purpose) DO NOTHING
	`
	tag, err := t.Exec(ctx, query, key.Email, key.Purpose, v.MAC, v.Issued, v.Expires)
	return tag.RowsAffected() != 0, err
}

// Reissue обнуляет ошибки нового кода, сохраняя общее окно ошибок.
func (t transaction) Reissue(ctx context.Context, key users.CodeKey, v users.Code) error {
	const query = `
		UPDATE auth_codes
		SET
		    issued_at = $3,
		    expires_at = $4,
		    code_mac = $5,
		    consumed_at = NULL,
		    code_failures = 0
		WHERE email = $1
		    AND purpose = $2
	`
	_, err := t.Exec(ctx, query, key.Email, key.Purpose, v.Issued, v.Expires, v.MAC)
	return err
}

// RecordFailure фиксирует неверный ввод в обоих счётчиках под блокировкой строки.
func (t transaction) RecordFailure(ctx context.Context, key users.CodeKey, v users.Code) error {
	const query = `
		UPDATE auth_codes
		SET
		    code_failures = $3,
		    window_failures = $4,
		    failure_window_start = $5,
		    failure_window_end = $6
		WHERE email = $1
		    AND purpose = $2
	`
	_, err := t.Exec(ctx, query, key.Email, key.Purpose,
		v.Failures, v.WindowFailures, v.WindowStart, v.WindowEnd)
	return err
}

// Consume затирает HMAC и сохраняет момент погашения кода.
func (t transaction) Consume(ctx context.Context, key users.CodeKey, now time.Time) error {
	const query = `
		UPDATE auth_codes
		SET
		    consumed_at = $3,
		    code_mac = $4
		WHERE email = $1
		    AND purpose = $2
	`
	_, err := t.Exec(ctx, query, key.Email, key.Purpose, now, make([]byte, 32))
	return err
}
