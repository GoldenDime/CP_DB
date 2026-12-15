// Package postgres хранит учётные записи, коды и сессии в PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/database"
	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/service"
)

const queryTimeout = 10 * time.Second

type Repository struct{ Pool *pgxpool.Pool }

type transaction struct{ pgx.Tx }

// Within повторяет только работу с БД. Причину ошибки переводим в отказ
// сценария после завершения всех попыток, чтобы database видел SQLSTATE.
func (r Repository) Within(ctx context.Context, actorID int64, fn func(context.Context, service.Tx) error) error {
	opts := database.Options{ActorID: actorID, Retry: true}

	err := database.Within(ctx, r.Pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, transaction{tx})
	})
	return queryError(err)
}

var errorCodes = map[string]string{
	"23503": "validation_failed",
	"23514": "validation_failed",
	"22001": "validation_failed",
	"22007": "validation_failed",
	"22008": "validation_failed",
	"22P02": "validation_failed",
	"22023": "validation_failed",
	"40P01": "busy_retry",
	"40001": "busy_retry",
	"55P03": "busy_retry",
	"57014": "db_timeout",
}

func queryError(err error) error {
	if err == nil {
		return nil
	}

	if _, ok := errors.AsType[*users.Error](err); ok || errors.Is(err, users.ErrMissing) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", users.ErrMissing, err)
	}

	var code string
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		code = "db_timeout"
	case database.Unavailable(err):
		code = "db_unavailable"
	default:
		dbErr, ok := errors.AsType[*pgconn.PgError](err)
		if !ok {
			return err
		}

		code = errorCodes[dbErr.Code]
		if dbErr.Code == "23505" {
			code = "conflict"
			if dbErr.ConstraintName == "users_email_key" {
				code = "email_taken"
			}
		}

		if code == "" {
			return err
		}
	}

	return fmt.Errorf("%w: %w", &users.Error{Code: code}, err)
}
