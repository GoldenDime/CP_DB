package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/database"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

// Repository обслуживает чтение и самостоятельные транзакции сверки.
type Repository struct {
	pool *pgxpool.Pool
}

// New подключает репозиторий к общему пулу приложения.
func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// GetBalance читает готовый остаток без обхода журнала операций.
func (r *Repository) GetBalance(ctx context.Context, studentID int64) (points.Balance, error) {
	const query = `
		SELECT
			value,
			GREATEST(0, value),
			GREATEST(0, -value),
			updated_at,
			checked_at
		FROM balances
		WHERE student_id = $1
	`
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var balance points.Balance
	err := r.pool.QueryRow(ctx, query, studentID).Scan(
		&balance.Balance, &balance.Available, &balance.Debt, &balance.Updated, &balance.Checked,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return points.Balance{}, points.ErrMissing
	}

	return balance, readError(err)
}

func readError(err error) error {
	if err == nil {
		return nil
	}

	switch database.SQLState(err) {
	case "40P01", "40001":
		return fmt.Errorf("%w: %w", points.ErrBusy, err)
	case "55P03", "57014":
		return fmt.Errorf("%w: %w", points.ErrTimeout, err)
	default:
		return err
	}
}
