// Package transport exposes point posting to modules sharing a PostgreSQL transaction.
package transport

import (
	"context"

	p "github.com/goldendime/it_project/backend/internal/points/pkg"
	"github.com/goldendime/it_project/backend/internal/points/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/points/service"
	"github.com/jackc/pgx/v5"
)

type Operation = p.Operation

var ErrSelf = p.ErrSelf
var ErrConflict = p.ErrConflict
var ErrInvalid = p.ErrInvalid

func LockKey(ctx context.Context, tx pgx.Tx, actor int64, key string) error {
	return (postgres.Repository{Tx: tx}).LockKey(ctx, actor, key)
}
func Find(ctx context.Context, tx pgx.Tx, actor int64, key string) (*Operation, error) {
	return (postgres.Repository{Tx: tx}).Find(ctx, actor, key)
}
func Post(ctx context.Context, tx pgx.Tx, op Operation) (int64, error) {
	return service.Post(ctx, postgres.Repository{Tx: tx}, op)
}
