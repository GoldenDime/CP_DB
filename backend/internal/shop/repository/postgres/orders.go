package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/jackc/pgx/v5"
)

const orderSelect = `
	SELECT
		o.id,
		o.student_id,
		o.product_id,
		o.pickup_code,
		o.product_name,
		o.student_name,
		o.group_number,
		o.purchase_price,
		o.created_at,
		purchase.id,
		issued.occurred_at + make_interval(days => policy.value::integer) AS return_deadline,
		history.events
	FROM v_orders AS o
	JOIN operations AS purchase
		ON purchase.order_id = o.id AND purchase.type = 'order_purchase'
	JOIN parameters AS policy
		ON policy.code = 'return_days'
	LEFT JOIN order_events AS issued
		ON issued.order_id = o.id AND issued.event_type = 'issued'
	CROSS JOIN LATERAL (
		SELECT jsonb_agg(
			jsonb_build_object('Status', event_type, 'Revision', revision, 'At', occurred_at)
			ORDER BY revision
		) AS events
		FROM order_events
		WHERE order_id = o.id
	) AS history
`

func scanOrder(row pgx.Row) (model.Order, error) {
	var o model.Order
	var events []byte
	err := row.Scan(
		&o.ID, &o.StudentID, &o.ProductID, &o.Code,
		&o.ProductName, &o.StudentName, &o.Group,
		&o.Price, &o.Created, &o.PurchaseOperation, &o.Deadline, &events,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, model.ErrMissing
	}
	if err != nil {
		return o, err
	}

	if err := json.Unmarshal(events, &o.Events); err != nil {
		return model.Order{}, fmt.Errorf("decode order events: %w", err)
	}
	if len(o.Events) == 0 {
		return model.Order{}, fmt.Errorf("missing order events for %d", o.ID)
	}

	return o, nil
}

// Order читает заказ в текущей транзакции, включая ещё не зафиксированные события.
func (t *transaction) Order(ctx context.Context, id int64) (model.Order, error) {
	const query = orderSelect + `
		WHERE o.id = $1
	`
	return scanOrder(t.tx.QueryRow(ctx, query, id))
}

// Order возвращает заказ со всей историей изменений статуса.
func (r *Repository) Order(ctx context.Context, id int64) (model.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	const query = orderSelect + `
		WHERE o.id = $1
	`
	return scanOrder(r.pool.QueryRow(ctx, query, id))
}

// OrderByCode находит заказ по уникальному коду выдачи.
func (r *Repository) OrderByCode(ctx context.Context, code string) (model.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	const query = orderSelect + `
		WHERE o.pickup_code = $1
	`
	return scanOrder(r.pool.QueryRow(ctx, query, code))
}

// Orders возвращает заказы студента от новых к старым с фильтром по статусу.
func (r *Repository) Orders(ctx context.Context, user int64, status string, page model.Page) ([]model.Order, error) {
	const query = orderSelect + `
		WHERE o.student_id = $1
		  AND ($2 = '' OR o.status::text = $2)
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT $3 OFFSET $4
	`
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	rows, err := r.pool.Query(ctx, query, user, status, page.Size, (page.Number-1)*page.Size)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []model.Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}

		items = append(items, o)
	}

	return items, rows.Err()
}
