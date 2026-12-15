package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/internal/admin/service"
	"github.com/goldendime/it_project/backend/internal/database"
)

type Repository struct{ Pool *pgxpool.Pool }

type transaction struct{ pgx.Tx }

// Within повторяет весь сценарий после взаимоблокировки. Внутри только действия с PostgreSQL.
func (r Repository) Within(ctx context.Context, actor int64, reason string, fn func(context.Context, service.Tx) error) error {
	opts := database.Options{ActorID: actor, Reason: reason, Retry: true}

	err := database.Within(ctx, r.Pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, transaction{tx})
	})
	return mapError(err)
}

var stateErrors = map[string]error{
	"23505": admin.ErrConflict,
	"23503": admin.ErrValidation,
	"23514": admin.ErrValidation,
	"22001": admin.ErrValidation,
	"22007": admin.ErrValidation,
	"22008": admin.ErrValidation,
	"22P02": admin.ErrValidation,
	"22023": admin.ErrValidation,
	"40P01": admin.ErrBusy,
	"40001": admin.ErrBusy,
	"55P03": admin.ErrBusy,
	"57014": admin.ErrTimeout,
}

// Сначала даём общей обвязке транзакции выполнить повторы, затем переводим SQLSTATE
// в ошибку модуля. Причина остаётся доступна через errors.As.
func mapError(err error) error {
	if err == nil {
		return nil
	}

	result := stateErrors[database.SQLState(err)]
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" && pgErr.ConstraintName == "users_email_key" {
		result = admin.ErrEmailTaken
	}

	switch {
	case errors.Is(err, pgx.ErrNoRows):
		result = admin.ErrMissing
	case errors.Is(err, context.DeadlineExceeded):
		result = admin.ErrTimeout
	case database.Unavailable(err):
		result = admin.ErrUnavailable
	}

	if result == nil {
		return err
	}

	return fmt.Errorf("%w: %w", result, err)
}

func (t transaction) ActorIsAdmin(ctx context.Context, id int64) (bool, error) {
	var ok bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM users u
		            JOIN user_roles ur ON ur.user_id = u.id
		            JOIN roles r ON r.id = ur.role_id
		        WHERE u.id = $1
		            AND u.is_active
		            AND NOT u.must_change_password
		            AND u.consent_at IS NOT NULL
		            AND r.code = 'admin')
	`
	err := t.QueryRow(ctx, query, id).Scan(&ok)

	return ok, err
}

// Проверяем причину до первой записи, чтобы имя из свободного текста не попало в аудит.
func (t transaction) ReasonContainsName(ctx context.Context, reason string) (bool, error) {
	const query = `
		SELECT EXISTS (
		    SELECT FROM users
		    WHERE strpos(lower($1), lower(full_name)) > 0
		) OR EXISTS (
		    SELECT FROM teachers
		    WHERE strpos(lower($1), lower(full_name)) > 0
		)
	`
	var found bool
	err := t.QueryRow(ctx, query, reason).Scan(&found)

	return found, err
}
