package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"time"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/jackc/pgx/v5"
)

// CreateOrder при совпадении кода выдачи повторяет только вставку заказа.
func (t *transaction) CreateOrder(ctx context.Context, student int64, p model.Product, at time.Time) (int64, error) {
	const alphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	for range 10 {
		var code [6]byte
		for i := range code {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
			if err != nil {
				return 0, err
			}

			code[i] = alphabet[n.Int64()]
		}

		var id int64
		const query = `
			INSERT INTO orders(pickup_code, purchase_price, created_at, student_id, product_id)
			    VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (pickup_code)
			    DO NOTHING
			RETURNING id
		`
		err := t.tx.QueryRow(ctx, query, string(code[:]), p.Price, at, student, p.ID).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return id, err
		}
	}

	return 0, fmt.Errorf("could not allocate pickup code")
}

// AddEvent добавляет следующую ревизию заказа с автором действия.
func (t *transaction) AddEvent(ctx context.Context, p service.OrderEvent) error {
	const query = `
		INSERT INTO order_events (order_id, event_type, revision, occurred_at, user_id)
		VALUES ($1, $2, $3, $4, $5)
	`
	_, err := t.tx.Exec(ctx, query, p.OrderID, p.Event.Status, p.Event.Revision, p.Event.At, p.ActorID)
	if err != nil {
		return fmt.Errorf("add order event: %w", err)
	}

	return nil
}

// LockOrder сначала блокирует строку заказа. Только следующий запрос в READ COMMITTED
// увидит события, зафиксированные за время ожидания этой блокировки.
func (t *transaction) LockOrder(ctx context.Context, id int64) (model.Order, error) {
	const query = `
		SELECT id
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`
	var locked int64
	err := t.tx.QueryRow(ctx, query, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Order{}, model.ErrMissing
	}

	if err != nil {
		return model.Order{}, fmt.Errorf("lock order: %w", err)
	}

	return t.Order(ctx, locked)
}
