// Package database управляет транзакциями PostgreSQL и контекстом аудита.
package database

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultTimeout = 15 * time.Second
	maxAttempts    = 4
)

// Options задаёт автора изменений и режим выполнения одного сценария.
type Options struct {
	ActorID  int64
	Reason   string
	ReadOnly bool
	Retry    bool
	Timeout  time.Duration
}

// Within ограничивает общее время всех попыток, включая BEGIN и COMMIT.
// При Retry функция должна заново читать состояние и не отправлять письма,
// не загружать файлы и не выполнять другие необратимые действия.
func Within(ctx context.Context, pool *pgxpool.Pool, opts Options, fn func(context.Context, pgx.Tx) error) error {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	mode := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	if opts.ReadOnly {
		// Число записей и страница истории должны относиться к одному снимку.
		mode = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	}

	return run(ctx, opts.Retry, func() error {
		return pgx.BeginTxFunc(ctx, pool, mode, func(tx pgx.Tx) error {
			if opts.ActorID != 0 || opts.Reason != "" {
				if err := setAudit(ctx, tx, opts); err != nil {
					return err
				}
			}

			return fn(ctx, tx)
		})
	})
}

// set_config с локальной областью не оставляет автора предыдущего запроса
// в соединении после возврата в пул.
func setAudit(ctx context.Context, tx pgx.Tx, opts Options) error {
	const query = `
		SELECT
		    set_config('app.user_id', $1, true),
		    set_config('app.reason', $2, true)
	`
	var actor string
	if opts.ActorID != 0 {
		actor = strconv.FormatInt(opts.ActorID, 10)
	}

	_, err := tx.Exec(ctx, query, actor, opts.Reason)
	return err
}

func run(ctx context.Context, retry bool, attempt func() error) error {
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		err := attempt()
		if err == nil || !retry || n >= maxAttempts {
			return err
		}

		// Только ошибки, при которых PostgreSQL гарантированно прервал транзакцию.
		code := SQLState(err)
		if code != "40001" && code != "40P01" {
			return err
		}
	}
}

// SQLState возвращает код PostgreSQL даже у обёрнутой ошибки.
func SQLState(err error) string {
	if e, ok := errors.AsType[*pgconn.PgError](err); ok {
		return e.Code
	}
	return ""
}

// Unavailable отличает сбой соединения от ошибки выполнения запроса.
func Unavailable(err error) bool {
	_, ok := errors.AsType[*pgconn.ConnectError](err)
	return ok || pgconn.SafeToRetry(err)
}
