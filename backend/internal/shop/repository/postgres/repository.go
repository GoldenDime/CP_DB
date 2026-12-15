package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/database"
	pointsPostgres "github.com/goldendime/it_project/backend/internal/points/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/shop/service"
)

const readTimeout = 15 * time.Second

type Repository struct{ pool *pgxpool.Pool }

type transaction struct {
	tx     pgx.Tx
	points service.Points
}

// New подключает магазин к пулу приложения.
func New(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }

// Transact связывает операции магазина и баллов с одной попыткой транзакции.
func (r *Repository) Transact(ctx context.Context, actorID int64, action func(context.Context, service.Tx) error) error {
	opts := database.Options{ActorID: actorID, Retry: true}
	return database.Within(ctx, r.pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		return action(ctx, &transaction{tx: tx, points: pointsPostgres.NewWriter(tx)})
	})
}

// Points проводит движения в той же транзакции, что и изменение заказа.
func (t *transaction) Points() service.Points { return t.points }
