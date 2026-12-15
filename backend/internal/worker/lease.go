// Package worker запускает фоновые задачи и следит за единственностью планировщика.
package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrBusy означает, что другая копия воркера уже удерживает блокировку.
var ErrBusy = errors.New("worker already running")

// Блокировка привязана к соединению. Возвращать его в пул нельзя:
// следующий запрос мог бы случайно унаследовать блокировку.
func acquire(ctx context.Context, pool *pgxpool.Pool) (*pgx.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire worker connection: %w", err)
	}

	session := conn.Hijack()
	const query = `
		SELECT pg_try_advisory_lock(hashtext('mai.worker'))
	`
	var locked bool

	if err := session.QueryRow(ctx, query).Scan(&locked); err != nil {
		return nil, errors.Join(fmt.Errorf("lock worker: %w", err), closeSession(session))
	}
	if !locked {
		return nil, errors.Join(ErrBusy, closeSession(session))
	}

	return session, nil
}

func closeSession(session *pgx.Conn) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return session.Close(ctx)
}

func checkSession(ctx context.Context, session *pgx.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if err := session.Ping(ctx); err != nil {
		return fmt.Errorf("lost worker connection: %w", err)
	}

	return nil
}
