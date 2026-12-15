package service_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/shop/service"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("BS_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated database with demo fixtures")
	}

	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)
	return pool
}

type fixture struct {
	pool           *pgxpool.Pool
	repo           *postgres.Repository
	student, staff int64
	balance        int32
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	pool := testPool(t)
	f := fixture{pool: pool, repo: postgres.New(pool)}
	const query = `
		SELECT b.student_id, b.value, ur.user_id
		FROM balances AS b
		JOIN user_roles AS ur ON ur.user_id <> b.student_id
		JOIN roles AS r ON r.id = ur.role_id
		WHERE r.code = 'shop'
		  AND b.value BETWEEN 1 AND 2147483647
		ORDER BY b.value DESC
		LIMIT 1
	`

	if err := pool.QueryRow(t.Context(), query).Scan(&f.student, &f.balance, &f.staff); err != nil {
		t.Fatal(err)
	}

	return f
}

func (f fixture) product(t *testing.T) service.PurchaseParams {
	t.Helper()
	s := service.New(f.repo, nil, nil, time.Now)
	p, err := s.CreateProduct(t.Context(), f.staff, model.Product{Name: "Test book", Price: f.balance, Stock: 1, OnSale: true}, nil)
	if err != nil {
		t.Fatal(err)
	}

	return service.PurchaseParams{StudentID: f.student, ProductID: p.ID, ExpectedPrice: p.Price, Key: actionKey()}
}

// До COMMIT все изменения уже выполнены в настоящей транзакции PostgreSQL.
// Ошибка в этот момент должна отменить и записи баллов, и изменения магазина.
type failingRepository struct {
	service.Repository
	failure error
}

func (r failingRepository) Transact(ctx context.Context, actor int64, fn func(context.Context, service.Tx) error) error {
	return r.Repository.Transact(ctx, actor, func(ctx context.Context, tx service.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		return r.failure
	})
}

type purchaseState struct {
	balance, stock                               int32
	orders, events, operations, movements, audit int
}

func (f fixture) state(t *testing.T, productID int32) purchaseState {
	t.Helper()
	const query = `
		SELECT
		    b.value, p.stock,
		    (SELECT COUNT(*) FROM orders),
		    (SELECT COUNT(*) FROM order_events),
		    (SELECT COUNT(*) FROM operations),
		    (SELECT COUNT(*) FROM ledger),
		    (SELECT COUNT(*) FROM audit_log)
		FROM balances AS b
		CROSS JOIN products AS p
		WHERE b.student_id = $1 AND p.id = $2
	`
	var s purchaseState
	err := f.pool.QueryRow(t.Context(), query, f.student, productID).Scan(
		&s.balance, &s.stock, &s.orders, &s.events, &s.operations, &s.movements, &s.audit,
	)
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func TestBP12BP17BP21Rollback(t *testing.T) {
	f := newFixture(t)
	p := f.product(t)
	failure := errors.New("fail before commit")
	broken := service.New(failingRepository{Repository: f.repo, failure: failure}, nil, nil, time.Now)
	before := f.state(t, p.ProductID)

	if _, err := broken.Purchase(t.Context(), p); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if got := f.state(t, p.ProductID); got != before {
		t.Fatalf("purchase rollback: got %+v, want %+v", got, before)
	}

	s := service.New(f.repo, nil, nil, time.Now)
	result, err := s.Purchase(t.Context(), p)
	if err != nil || result.Repeated {
		t.Fatal(result, err)
	}

	after := f.state(t, p.ProductID)
	if after.balance != 0 || after.stock != 0 || after.orders != before.orders+1 || after.events != before.events+1 ||
		after.operations != before.operations+1 || after.movements != before.movements+1 || after.audit <= before.audit {
		t.Fatalf("purchase: before %+v, after %+v", before, after)
	}

	cancel := service.CompensationParams{ActorID: f.student, OrderID: result.Order.ID, Key: actionKey()}
	if _, err := broken.CancelOrder(t.Context(), cancel); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if got := f.state(t, p.ProductID); got != after {
		t.Fatalf("cancel rollback: got %+v, want %+v", got, after)
	}
	if _, err := s.CancelOrder(t.Context(), cancel); err != nil {
		t.Fatal(err)
	}

	restored := f.state(t, p.ProductID)
	if restored.balance != before.balance || restored.stock != before.stock ||
		restored.events != after.events+1 || restored.movements != after.movements+1 || restored.audit <= after.audit {
		t.Fatalf("cancel: before %+v, after %+v", after, restored)
	}
}

func TestBP10BP12ConcurrentPurchasesOnOneBalance(t *testing.T) {
	f := newFixture(t)
	s := service.New(f.repo, nil, nil, time.Now)

	// Товары разные. Конкуренция возникает только на строке баланса.
	requests := []service.PurchaseParams{f.product(t), f.product(t)}
	results := make([]service.Result, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, p := range requests {
		wg.Go(func() {
			<-start
			results[i], errs[i] = s.Purchase(t.Context(), p)
		})
	}

	close(start)
	wg.Wait()
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	if errs[winner] != nil || !errors.Is(errs[1-winner], model.ErrFunds) {
		t.Fatal(errs)
	}

	for i, p := range requests {
		state := f.state(t, p.ProductID)
		if state.balance != 0 || (i == winner && state.stock != 0) || (i != winner && state.stock != 1) {
			t.Fatalf("product %d: %+v", i, state)
		}
	}

	_, err := s.CancelOrder(t.Context(), service.CompensationParams{
		ActorID: f.student, OrderID: results[winner].Order.ID, Key: actionKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBP13BP14BP15BP16BP17OrderLifecycle(t *testing.T) {
	f := newFixture(t)
	p := f.product(t)
	now := time.Now()
	s := service.New(f.repo, nil, nil, func() time.Time { return now })
	first, err := s.Purchase(t.Context(), p)
	if err != nil || len(first.Order.Code) != 6 {
		t.Fatal(first, err)
	}

	// Повтор должен найти исходную покупку после смены цены и продажи последней единицы.
	newPrice := p.ExpectedPrice + 1
	_, err = s.UpdateProduct(t.Context(), service.UpdateProductParams{
		ActorID: f.staff, ProductID: p.ProductID, Patch: model.Patch{Price: &newPrice},
	})
	if err != nil {
		t.Fatal(err)
	}

	repeat, err := s.Purchase(t.Context(), p)
	if err != nil || !repeat.Repeated || repeat.Operation != first.Operation || repeat.Order.Price != p.ExpectedPrice {
		t.Fatal(repeat, err)
	}

	other := p
	other.ProductID++
	if _, err := s.Purchase(t.Context(), other); !errors.Is(err, model.ErrConflict) {
		t.Fatal(err)
	}

	id := first.Order.ID
	cancel := service.CompensationParams{ActorID: f.staff, OrderID: id, Key: actionKey()}
	if _, err := s.CancelOrder(t.Context(), cancel); !errors.Is(err, model.ErrMissing) {
		t.Fatal(err)
	}

	issue := service.IssueOrderParams{ActorID: f.staff, OrderID: id}
	issued, err := s.IssueOrder(t.Context(), issue)
	if err != nil || issued.Order.Deadline == nil || issued.Operation != 0 {
		t.Fatal(issued, err)
	}

	again, err := s.IssueOrder(t.Context(), issue)
	if err != nil || !again.Repeated || again.Order.Last().Revision != 2 {
		t.Fatal(again, err)
	}

	cancel.ActorID = f.student
	if _, err := s.CancelOrder(t.Context(), cancel); !errors.Is(err, model.ErrStatus) {
		t.Fatal(err)
	}
	if _, err := s.ReturnOrder(t.Context(), cancel); !errors.Is(err, model.ErrSelf) {
		t.Fatal(err)
	}

	refund := service.CompensationParams{ActorID: f.staff, OrderID: id, Key: actionKey()}
	deadline := *issued.Order.Deadline
	now = deadline.Add(time.Nanosecond)
	if _, err := s.ReturnOrder(t.Context(), refund); !errors.Is(err, model.ErrExpired) {
		t.Fatal(err)
	}

	now = deadline
	returned, err := s.ReturnOrder(t.Context(), refund)
	if err != nil || returned.Repeated || returned.Order.Last().Revision != 3 {
		t.Fatal(returned, err)
	}

	now = deadline.Add(time.Hour)
	repeated, err := s.ReturnOrder(t.Context(), refund)
	if err != nil || !repeated.Repeated || repeated.Operation != returned.Operation {
		t.Fatal(repeated, err)
	}

	state := f.state(t, p.ProductID)
	if state.stock != 1 || state.balance != f.balance {
		t.Fatal(state)
	}
}

func TestBP12ConcurrentPurchaseUUIDCase(t *testing.T) {
	f := newFixture(t)
	s := service.New(f.repo, nil, nil, time.Now)
	p := f.product(t)

	// Гарантируем хотя бы одну букву в случайном ключе.
	p.Key = "a" + p.Key[1:]
	before := f.state(t, p.ProductID)
	results := make([]service.Result, 2)
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup

	for i, key := range []string{p.Key, strings.ToUpper(p.Key)} {
		wg.Go(func() {
			request := p
			request.Key = key
			<-start
			results[i], errs[i] = s.Purchase(t.Context(), request)
		})
	}

	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	if results[0].Repeated == results[1].Repeated || results[0].Order.ID != results[1].Order.ID ||
		results[0].Operation != results[1].Operation {
		t.Fatal(results)
	}

	after := f.state(t, p.ProductID)
	if after.balance != 0 || after.stock != 0 || after.orders != before.orders+1 || after.movements != before.movements+1 {
		t.Fatalf("before %+v, after %+v", before, after)
	}
}
