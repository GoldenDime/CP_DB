package service_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	pointsPostgres "github.com/goldendime/it_project/backend/internal/points/repository/postgres"
	pointsService "github.com/goldendime/it_project/backend/internal/points/service"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/shop/service"
)

// Для тестов нужна одноразовая база с данными db/seed/demo.sql.
func TestBP12ConcurrentPurchaseAndReturn(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	var err error
	var student, competitor, staff, before, competitorBefore int64
	const query = `
		SELECT
		    student_id,
		    value
		FROM balances
		WHERE value >= 1
		ORDER BY value DESC
		LIMIT 1
	`

	if err = pool.QueryRow(ctx, query).Scan(&student, &before); err != nil {
		t.Fatal(err)
	}

	const competitorQuery = `
		SELECT student_id, value
		FROM balances
		WHERE value >= 1 AND student_id <> $1
		ORDER BY value DESC
		LIMIT 1
	`

	if err = pool.QueryRow(ctx, competitorQuery, student).Scan(&competitor, &competitorBefore); err != nil {
		t.Fatal(err)
	}

	const selectUserRolesQuery = `
		SELECT user_id
		FROM user_roles
		    JOIN roles ON roles.id = role_id
		WHERE code = 'shop'
		    AND user_id <> $1
		    AND user_id <> $2
		LIMIT 1
	`

	if err = pool.QueryRow(ctx, selectUserRolesQuery, student, competitor).Scan(&staff); err != nil {
		t.Fatal(err)
	}

	s := service.New(postgres.New(pool), pointsService.New(pointsPostgres.New(pool)), nil, time.Now)
	p, err := s.CreateProduct(ctx, staff, model.Product{Name: "Test mug", Price: 1, Stock: 1, OnSale: true}, nil)
	if err != nil {
		t.Fatal(err)
	}

	keys := []string{actionKey(), actionKey()}
	type attempt struct {
		actor  int64
		key    string
		result service.Result
		err    error
	}
	ch := make(chan attempt, 2)

	var wg sync.WaitGroup
	for i, actor := range []int64{student, competitor} {
		key := keys[i]
		actor := actor
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := s.Purchase(ctx, service.PurchaseParams{StudentID: actor, ProductID: p.ID, ExpectedPrice: 1, Key: key})
			ch <- attempt{actor, key, result, err}
		}()
	}

	wg.Wait()
	close(ch)
	var win attempt
	var refused int

	for a := range ch {
		if a.err == nil {
			win = a
			continue
		}

		if !errors.Is(a.err, model.ErrOutOfStock) {
			t.Fatal(a.err)
		}

		refused++
	}

	if win.result.Order.ID == 0 || refused != 1 {
		t.Fatal("expected exactly one purchase")
	}

	id := win.result.Order.ID
	repeat, err := s.Purchase(ctx, service.PurchaseParams{StudentID: win.actor, ProductID: p.ID, ExpectedPrice: 1, Key: win.key})
	if err != nil || repeat.Order.ID != id || !repeat.Repeated {
		t.Fatalf("repeat: %v, %v", repeat, err)
	}

	if _, err = s.IssueOrder(ctx, service.IssueOrderParams{ActorID: win.actor, OrderID: id}); !errors.Is(err, model.ErrSelf) {
		t.Fatalf("own issue: %v", err)
	}
	if _, err = s.IssueOrder(ctx, service.IssueOrderParams{ActorID: staff, OrderID: id}); err != nil {
		t.Fatal(err)
	}

	result, err := s.ReturnOrder(ctx, service.CompensationParams{ActorID: staff, OrderID: id, Key: actionKey()})
	if err != nil {
		t.Fatal(err)
	}

	if last := result.Order.Last(); last.Status != "returned" || last.Revision != 3 {
		t.Fatal(last)
	}

	var balance int64
	var stock int32
	const selectBalancesQuery = `
		SELECT
		    b.value,
		    p.stock
		FROM balances b,
		    products p
		WHERE b.student_id = $1
		    AND p.id = $2
	`

	if err = pool.QueryRow(ctx, selectBalancesQuery, student, p.ID).Scan(&balance, &stock); err != nil {
		t.Fatal(err)
	}
	if balance != before || stock != 1 {
		t.Fatalf("student balance=%d, want=%d, stock=%d", balance, before, stock)
	}

	var competitorAfter int64
	if err = pool.QueryRow(ctx, `SELECT value FROM balances WHERE student_id = $1`, competitor).Scan(&competitorAfter); err != nil {
		t.Fatal(err)
	}
	if competitorAfter != competitorBefore {
		t.Fatalf("competitor balance=%d, want=%d", competitorAfter, competitorBefore)
	}

	var productOrders int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM orders WHERE product_id = $1`, p.ID).Scan(&productOrders); err != nil {
		t.Fatal(err)
	}
	if productOrders != 1 {
		t.Fatalf("last unit was sold %d times, want exactly once", productOrders)
	}
}

func actionKey() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func TestFT17CatalogAndFT18PriceConfirmation(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	var err error
	var id, staff int64
	const query = `
		SELECT student_id
		FROM balances
		WHERE value >= 3
		ORDER BY value DESC
		LIMIT 1
	`

	if err = pool.QueryRow(ctx, query).Scan(&id); err != nil {
		t.Fatal(err)
	}

	const selectUserRolesQuery = `
		SELECT user_id
		FROM user_roles
		    JOIN roles ON roles.id = role_id
		WHERE code = 'shop'
		    AND user_id <> $1
		LIMIT 1
	`

	if err = pool.QueryRow(ctx, selectUserRolesQuery, id).Scan(&staff); err != nil {
		t.Fatal(err)
	}

	s := service.New(postgres.New(pool), pointsService.New(pointsPostgres.New(pool)), nil, time.Now)
	p, err := s.CreateProduct(ctx, staff, model.Product{Name: "Test pen", Price: 1, Stock: 2, OnSale: true}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// После изменения цены в каталоге старый заказ должен сохранить цену 1.
	oldOrder, err := s.Purchase(ctx, service.PurchaseParams{StudentID: id, ProductID: p.ID, ExpectedPrice: 1, Key: actionKey()})
	if err != nil {
		t.Fatal(err)
	}

	p.Stock-- // Одна из двух единиц уже куплена.
	price, stock, wrong := int32(2), int32(3), int32(0)
	if _, err = s.UpdateProduct(ctx, service.UpdateProductParams{ActorID: staff, ProductID: p.ID, Patch: model.Patch{Price: &price, Stock: &stock, ExpectedStock: &wrong}}); err == nil {
		t.Fatal("stale catalog patch accepted")
	}

	name, description := "Pen", "blue"
	onSale := true
	p, err = s.UpdateProduct(ctx, service.UpdateProductParams{ActorID: staff, ProductID: p.ID, Patch: model.Patch{Name: &name, Description: &description, Price: &price, Stock: &stock, ExpectedStock: &p.Stock, OnSale: &onSale}})
	if err != nil || p.Stock != 3 || p.Price != 2 {
		t.Fatal(p, err)
	}

	if _, err = s.Purchase(ctx, service.PurchaseParams{StudentID: id, ProductID: p.ID, ExpectedPrice: 1, Key: actionKey()}); err == nil {
		t.Fatal("stale price accepted")
	}

	key := actionKey()
	result, err := s.Purchase(ctx, service.PurchaseParams{StudentID: id, ProductID: p.ID, ExpectedPrice: price, Key: key})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = s.Purchase(ctx, service.PurchaseParams{StudentID: id, ProductID: p.ID, ExpectedPrice: 3, Key: key}); err == nil {
		t.Fatal("reused key accepted")
	}

	o, err := s.ByCode(ctx, result.Order.Code)
	if err != nil || o.ID != result.Order.ID {
		t.Fatal(o, err)
	}

	if _, err = s.MyOrder(ctx, staff, o.ID); !errors.Is(err, model.ErrMissing) {
		t.Fatal(err)
	}
	if _, err = s.MyOrder(ctx, id, o.ID); err != nil {
		t.Fatal(err)
	}

	storedOldOrder, err := s.MyOrder(ctx, id, oldOrder.Order.ID)
	if err != nil || storedOldOrder.Price != 1 {
		t.Fatalf("historical order price changed after catalog update: %+v, %v", storedOldOrder, err)
	}

	items, err := s.Orders(ctx, id, "placed", model.Page{Number: 1, Size: 50})
	if err != nil || len(items) == 0 {
		t.Fatal(items, err)
	}

	products, _, err := s.Showcase(ctx, id, model.Page{Number: 1, Size: 100})
	if err != nil || len(products) == 0 {
		t.Fatal(products, err)
	}

	cancel := actionKey()
	cancelled, err := s.CancelOrder(ctx, service.CompensationParams{ActorID: id, OrderID: o.ID, Key: cancel})
	if err != nil || cancelled.Order.Last().Status != "cancelled" {
		t.Fatal(cancelled, err)
	}

	repeat, err := s.CancelOrder(ctx, service.CompensationParams{ActorID: id, OrderID: o.ID, Key: cancel})
	if err != nil || !repeat.Repeated || repeat.Operation != cancelled.Operation {
		t.Fatal(repeat, err)
	}

	if _, err = s.IssueOrder(ctx, service.IssueOrderParams{ActorID: staff, OrderID: o.ID}); err == nil {
		t.Fatal("issued cancelled order")
	}
}
