package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Shop interface {
	// Showcase возвращает страницу витрины и текущий баланс студента.
	Showcase(context.Context, int64, model.Page) ([]model.Product, int64, error)

	// Products возвращает страницу полного каталога для сотрудника магазина.
	Products(context.Context, model.Page) ([]model.Product, error)

	// CreateProduct проверяет данные товара, сохраняет фото при наличии и создаёт карточку.
	CreateProduct(context.Context, int64, model.Product, []byte) (model.Product, error)

	// UpdateProduct проверяет ожидаемый остаток и сохраняет изменения товара.
	UpdateProduct(context.Context, service.UpdateProductParams) (model.Product, error)

	// OpenPhoto открывает фотографию товара и возвращает поток данных и MIME-тип для HTTP-ответа.
	OpenPhoto(context.Context, string) (io.ReadCloser, string, error)

	// Purchase оформляет заказ, списывает баллы и уменьшает остаток товара в одной транзакции.
	Purchase(context.Context, service.PurchaseParams) (service.Result, error)

	// IssueOrder регистрирует выдачу оформленного заказа сотрудником магазина.
	IssueOrder(context.Context, service.IssueOrderParams) (service.Result, error)

	// CancelOrder отменяет невыданный заказ по запросу покупателя и возвращает баллы и товар.
	CancelOrder(context.Context, service.CompensationParams) (service.Result, error)

	// ReturnOrder проверяет срок возврата выданного заказа и восстанавливает баланс и остаток товара.
	ReturnOrder(context.Context, service.CompensationParams) (service.Result, error)

	// StaffActions сообщает, может ли сотрудник выдать заказ и принять возврат соответственно.
	StaffActions(model.Order, int64) (bool, bool)

	// Orders возвращает заказы студента от новых к старым с фильтром по статусу.
	Orders(context.Context, int64, string, model.Page) ([]model.Order, error)

	// MyOrder возвращает заказ только его владельцу.
	MyOrder(context.Context, int64, int64) (model.Order, error)

	// ByCode находит заказ по коду выдачи для сотрудника магазина.
	ByCode(context.Context, string) (model.Order, error)
}

type Handler struct{ shop Shop }

// New подключает сценарии магазина к HTTP.
func New(shop Shop) *Handler { return &Handler{shop: shop} }

// Register оставляет чтение фото публичным и проверяет роль для остальных запросов.
func (h *Handler) Register(r chi.Router) {
	r.Get("/showcase", web.Require("student", h.showcase))
	r.Get("/shop/products", web.Require("shop", h.products))
	r.Post("/shop/products", web.Require("shop", h.createProduct))
	r.Patch("/shop/products/{id}", web.Require("shop", h.patch))
	r.Put("/shop/products/{id}/photo", web.Require("shop", h.setPhoto))
	r.Get("/files/products/{name}", h.photo)
	r.Post("/student/orders", web.Require("student", h.purchase))
	r.Get("/student/orders", web.Require("student", h.orders))
	r.Get("/student/orders/{id}", web.Require("student", h.order))
	r.Post("/student/orders/{id}/cancel", web.Require("student", h.cancelOrder))
	r.Get("/shop/orders/by-code/{code}", web.Require("shop", h.byCode))
	r.Post("/shop/orders/{id}/issue", web.Require("shop", h.issueOrder))
	r.Post("/shop/orders/{id}/return", web.Require("shop", h.returnOrder))
}

var errorStatus = map[error]int{
	model.ErrSelf:       http.StatusForbidden,
	model.ErrMissing:    http.StatusNotFound,
	model.ErrProduct:    http.StatusNotFound,
	model.ErrPhoto:      http.StatusUnprocessableEntity,
	model.ErrValidation: http.StatusUnprocessableEntity,
	model.ErrLarge:      http.StatusRequestEntityTooLarge,
	model.ErrConflict:   http.StatusConflict,
	model.ErrNotOnSale:  http.StatusConflict,
	model.ErrOutOfStock: http.StatusConflict,
	model.ErrFunds:      http.StatusConflict,
	model.ErrStatus:     http.StatusConflict,
	model.ErrExpired:    http.StatusConflict,
}

func fail(w http.ResponseWriter, err error) {
	if price, ok := errors.AsType[*model.PriceChanged](err); ok {
		web.Failure(w, http.StatusConflict, "price_changed", dto{
			"expected_price": fmt.Sprint(price.Expected),
			"current_price":  fmt.Sprint(price.Current),
		})
		return
	}
	if stock, ok := errors.AsType[*model.StockConflict](err); ok {
		web.Failure(w, http.StatusConflict, "stock_conflict", dto{"current_stock": stock.Current})
		return
	}

	for cause, status := range errorStatus {
		if errors.Is(err, cause) {
			web.Fail(w, status, cause.Error())
			return
		}
	}

	slog.Error("shop request failed", "error", err)
	web.Fail(w, http.StatusInternalServerError, "internal_error")
}

func page(r *http.Request) (model.Page, error) {
	p := model.Page{Number: 1, Size: 50}
	for _, v := range []struct {
		name   string
		target *int
		max    int
	}{{"page", &p.Number, 1_000_000}, {"page_size", &p.Size, 100}} {
		if s := r.URL.Query().Get(v.name); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > v.max {
				return p, model.ErrValidation
			}

			*v.target = n
		}
	}

	return p, nil
}

type dto map[string]any
