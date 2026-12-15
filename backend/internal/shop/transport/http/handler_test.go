package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type stubShop struct {
	Shop
	purchase service.PurchaseParams
	result   service.Result
}

func (s *stubShop) Purchase(_ context.Context, p service.PurchaseParams) (service.Result, error) {
	s.purchase = p
	return s.result, nil
}

func (s *stubShop) Showcase(context.Context, int64, model.Page) ([]model.Product, int64, error) {
	return nil, 0, nil
}

func TestBP12PurchaseContract(t *testing.T) {
	const key = "ABCDEFAB-1234-abcd-1234-123456789abc"
	const body = `{"product_id":"7","expected_price":"5","idempotency_key":"` + key + `"}`
	shop := &stubShop{result: service.Result{
		Operation: 42,
		Order:     model.Order{ID: 99, ProductID: 7, Price: 5, StudentID: 1, Events: []model.Event{{Status: model.Placed, Revision: 1}}},
	}}
	router := chi.NewRouter()
	New(shop).Register(router)

	for i, status := range []int{http.StatusCreated, http.StatusOK} {
		shop.result.Repeated = i > 0
		r := httptest.NewRequest(http.MethodPost, "/student/orders", strings.NewReader(body))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, web.WithUser(r, 1, nil, true))
		want := service.PurchaseParams{StudentID: 1, ProductID: 7, ExpectedPrice: 5, Key: key}
		if w.Code != status || shop.purchase != want {
			t.Fatal(w.Code, shop.purchase, w.Body.String())
		}

		var data map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}

		for field, value := range map[string]any{
			"id": "99", "order_id": "99", "operation_id": "42", "product_id": "7", "purchase_price": "5",
			"revision": float64(1), "issued_at": nil, "return_deadline": nil,
		} {
			if got, ok := data[field]; !ok || got != value {
				t.Fatal(field, data)
			}
		}
	}
}

func TestBP14RolesAndPublicPhoto(t *testing.T) {
	router := chi.NewRouter()
	New(&stubShop{}).Register(router)
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodPost, "/shop/products", 403},
		{http.MethodPatch, "/shop/products/1", 403},
		{http.MethodPut, "/shop/products/1/photo", 403},
		{http.MethodPost, "/shop/orders/1/issue", 403},
		{http.MethodPost, "/shop/orders/1/return", 403},
		{http.MethodGet, "/showcase", 200},
		{http.MethodGet, "/files/products/no-photo.png", 200},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		if tc.path != "/files/products/no-photo.png" {
			r = web.WithUser(r, 1, nil, true)
		}

		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(tc, w.Code)
		}
		if tc.path == "/showcase" && !strings.Contains(w.Body.String(), `"items":[]`) {
			t.Fatal(w.Body.String())
		}
		if tc.path == "/files/products/no-photo.png" && w.Header().Get("Content-Type") != "image/svg+xml" {
			t.Fatal(w.Header())
		}
	}
}

func TestBP14CatalogConflictDetails(t *testing.T) {
	for _, tc := range []struct {
		err     error
		code    string
		details map[string]any
	}{
		{&model.PriceChanged{Expected: 2, Current: 3}, "price_changed", map[string]any{"expected_price": "2", "current_price": "3"}},
		{&model.StockConflict{Current: 0}, "stock_conflict", map[string]any{"current_stock": float64(0)}},
		{model.ErrConflict, "idempotency_conflict", nil},
	} {
		w := httptest.NewRecorder()
		fail(w, fmt.Errorf("private cause: %w", tc.err))
		var response struct {
			Error struct {
				Code    string
				Details map[string]any
			}
		}

		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if w.Code != 409 || response.Error.Code != tc.code || !reflect.DeepEqual(response.Error.Details, tc.details) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
