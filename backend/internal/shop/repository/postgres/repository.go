package postgres

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	points "github.com/goldendime/it_project/backend/internal/points/transport"
	model "github.com/goldendime/it_project/backend/internal/shop/pkg"
	"github.com/goldendime/it_project/backend/internal/shop/repository/postgres/store"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool    *pgxpool.Pool
	db      store.DBTX
	tx      pgx.Tx
	queries *store.Queries
}

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, db: pool, queries: store.New(pool)}
}

func (r *Repository) Transact(ctx context.Context, actor int64, fn func(service.Repository) error) error {
	for attempt := 0; ; attempt++ {
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
			const query = `
				SELECT
				    set_config('app.user_id', $1, TRUE)
			`
			if _, err := tx.Exec(ctx, query, strconv.FormatInt(actor, 10)); err != nil {
				return err
			}
			return fn(&Repository{pool: r.pool, db: tx, tx: tx, queries: r.queries.WithTx(tx)})
		})
		var pgErr *pgconn.PgError
		if attempt == 3 || !errors.As(err, &pgErr) || (pgErr.Code != "40001" && pgErr.Code != "40P01") {
			return err
		}
	}
}
func (r *Repository) LockKey(ctx context.Context, actor int64, key string) error {
	return points.LockKey(ctx, r.tx, actor, key)
}
func (r *Repository) Movement(ctx context.Context, actor int64, key string) (*model.Movement, error) {
	op, err := points.Find(ctx, r.tx, actor, key)
	if err != nil || op == nil {
		return nil, err
	}
	return &model.Movement{ID: op.ID, Student: op.StudentID, Actor: op.ActorID, Order: op.OrderID, Original: op.OriginalID, Amount: op.Amount, Kind: op.Type, Key: op.Key}, nil
}
func (r *Repository) Post(ctx context.Context, m model.Movement) (int64, error) {
	return points.Post(ctx, r.tx, points.Operation{StudentID: m.Student, ActorID: m.Actor, OrderID: m.Order, OriginalID: m.Original, Amount: m.Amount, Type: m.Kind, Key: m.Key})
}
func (r *Repository) Balance(ctx context.Context, id int64, lock bool) (int64, error) {
	const selectBalancesQuery = `
		SELECT value
		FROM balances
		WHERE student_id = $1
	`
	query := selectBalancesQuery
	if lock {
		query += " FOR UPDATE"
	}
	var value int64
	err := r.db.QueryRow(ctx, query, id).Scan(&value)
	return value, err
}
func product(p store.Product) model.Product {
	return model.Product{ID: p.ID, Name: p.Name, Description: p.Description, Photo: p.PhotoPath, Price: p.Price, Stock: p.Stock, OnSale: p.OnSale}
}
func (r *Repository) Products(ctx context.Context, showcase bool, page model.Page) ([]model.Product, error) {
	rows, err := r.queries.ListProducts(ctx, store.ListProductsParams{OnlyOnSale: showcase, PageSize: int32(page.Size), PageOffset: int32((page.Number - 1) * page.Size)})
	if err != nil {
		return nil, err
	}
	items := make([]model.Product, 0, len(rows))
	for _, row := range rows {
		items = append(items, product(row))
	}
	return items, nil
}
func (r *Repository) Product(ctx context.Context, id int32) (model.Product, error) {
	p, err := r.queries.LockProduct(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = model.ErrProduct
	}
	return product(p), err
}
func (r *Repository) CreateProduct(ctx context.Context, p model.Product) (model.Product, error) {
	record, err := r.queries.CreateProduct(ctx, store.CreateProductParams{Name: p.Name, Description: p.Description, PhotoPath: p.Photo, Price: p.Price, Stock: p.Stock, OnSale: p.OnSale})
	return product(record), err
}
func (r *Repository) UpdateProduct(ctx context.Context, p model.Product) (model.Product, error) {
	record, err := r.queries.UpdateProduct(ctx, store.UpdateProductParams{ID: p.ID, Name: p.Name, Description: p.Description, PhotoPath: p.Photo, Price: p.Price, Stock: p.Stock, OnSale: p.OnSale})
	return product(record), err
}
func (r *Repository) CreateOrder(ctx context.Context, student int64, p model.Product, at time.Time) (int64, error) {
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
		err := r.db.QueryRow(ctx, query, string(code[:]), p.Price, at, student, p.ID).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return id, err
		}
	}
	return 0, fmt.Errorf("could not allocate pickup code")
}
func (r *Repository) AddEvent(ctx context.Context, id, actor int64, e model.Event) error {
	const query = `
		INSERT INTO order_events(order_id, event_type, revision, occurred_at, user_id)
		    VALUES ($1, $2, $3, $4, $5)
	`
	_, err := r.db.Exec(ctx, query, id, e.Status, e.Revision, e.At, actor)
	return err
}
func (r *Repository) LockOrder(ctx context.Context, id int64) error {
	var locked int64
	const query = `
		SELECT id
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`
	err := r.db.QueryRow(ctx, query, id).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrMissing
	}
	return err
}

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
	err := row.Scan(&o.ID, &o.StudentID, &o.ProductID, &o.Code, &o.ProductName, &o.StudentName, &o.Group, &o.Price, &o.Created, &o.PurchaseOperation, &o.Deadline, &events)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, model.ErrMissing
	}
	if err != nil {
		return o, err
	}
	if err := json.Unmarshal(events, &o.Events); err != nil {
		return model.Order{}, fmt.Errorf("decode order events: %w", err)
	}
	return o, nil
}
func (r *Repository) Order(ctx context.Context, id int64) (model.Order, error) {
	const query = orderSelect + `WHERE o.id = $1`
	return scanOrder(r.db.QueryRow(ctx, query, id))
}
func (r *Repository) OrderByCode(ctx context.Context, code string) (model.Order, error) {
	const query = orderSelect + `WHERE o.pickup_code = $1`
	return scanOrder(r.db.QueryRow(ctx, query, code))
}
func (r *Repository) Orders(ctx context.Context, user int64, status string, page model.Page) ([]model.Order, error) {
	const query = orderSelect + `
		WHERE o.student_id = $1
		  AND ($2 = '' OR o.status::text = $2)
		ORDER BY o.created_at DESC, o.id DESC
		LIMIT $3 OFFSET $4
	`
	rows, err := r.db.Query(ctx, query, user, status, page.Size, (page.Number-1)*page.Size)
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
