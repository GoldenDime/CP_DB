// Package postgres хранит расписание и ведомости в PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	"github.com/goldendime/it_project/backend/internal/database"
	pointsPostgres "github.com/goldendime/it_project/backend/internal/points/repository/postgres"
)

type Repository struct{ pool *pgxpool.Pool }

// New подключает расписание, ведомости и импорт к одному пулу.
func New(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

type txn struct {
	tx     pgx.Tx
	write  bool
	points service.Points
}

func (r txn) Points() service.Points { return r.points }

type queryer interface {
	// Query выполняет запрос и возвращает набор строк, который вызывающий код должен закрыть.
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func list[T any](ctx context.Context, q queryer, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}

	return pgx.CollectRows(rows, pgx.RowToStructByPos[T])
}

func classify(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return a.ErrMissing
	}

	switch database.SQLState(err) {
	case "40P01", "40001":
		return fmt.Errorf("%w: %w", a.ErrRetry, err)
	case "55P03", "57014":
		return fmt.Errorf("%w: %w", a.ErrTimeout, err)
	}

	return err
}

// ReadSheet удерживает один снимок для списка студентов и ревизии.
func (r *Repository) ReadSheet(ctx context.Context, read func(context.Context, service.SheetReader) error) error {
	opts := database.Options{ReadOnly: true, Retry: true}

	err := database.Within(ctx, r.pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		return read(ctx, txn{tx: tx})
	})
	return classify(err)
}

// WriteSheet создаёт новый объект проведения баллов на каждой попытке.
// До завершения транзакции все запросы идут через один tx.
func (r *Repository) WriteSheet(ctx context.Context, actorID int64, reason string, write func(context.Context, service.Tx) error) error {
	opts := database.Options{ActorID: actorID, Reason: reason, Retry: true}

	err := database.Within(ctx, r.pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		return write(ctx, txn{tx: tx, write: true, points: pointsPostgres.NewWriter(tx)})
	})
	return classify(err)
}
