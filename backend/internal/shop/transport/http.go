package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	model "github.com/goldendime/it_project/backend/internal/shop/pkg"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type PhotoReader interface {
	Open(context.Context, string) (io.ReadCloser, string, error)
}
type Handler struct {
	shop   *service.Service
	photos PhotoReader
}

func New(shop *service.Service, photos PhotoReader) *Handler { return &Handler{shop, photos} }
func (h *Handler) Register(r chi.Router) {
	r.Get("/showcase", web.Require("student", h.products(true)))
	r.Get("/shop/products", web.Require("shop", h.products(false)))
	r.Post("/shop/products", web.Require("shop", h.createProduct))
	r.Patch("/shop/products/{id}", web.Require("shop", h.patch))
	r.Put("/shop/products/{id}/photo", web.Require("shop", h.setPhoto))
	r.Get("/files/products/{name}", h.photo)
	r.Post("/student/orders", web.Require("student", h.purchase))
	r.Get("/student/orders", web.Require("student", h.orders))
	r.Get("/student/orders/{id}", web.Require("student", h.order))
	r.Post("/student/orders/{id}/cancel", web.Require("student", h.transition("cancelled")))
	r.Get("/shop/orders/by-code/{code}", web.Require("shop", h.byCode))
	r.Post("/shop/orders/{id}/issue", web.Require("shop", h.transition("issued")))
	r.Post("/shop/orders/{id}/return", web.Require("shop", h.transition("returned")))
}
func fail(w http.ResponseWriter, err error) {
	var conflict *model.Conflict
	switch {
	case errors.As(err, &conflict):
		web.Failure(w, 409, conflict.Code, conflict.Details)
	case errors.Is(err, model.ErrSelf):
		web.Fail(w, 403, err.Error())
	case errors.Is(err, model.ErrMissing), errors.Is(err, model.ErrProduct):
		web.Fail(w, 404, err.Error())
	case errors.Is(err, model.ErrPhoto), errors.Is(err, model.ErrValidation):
		web.Fail(w, 422, err.Error())
	case errors.Is(err, model.ErrLarge):
		web.Fail(w, 413, err.Error())
	default:
		slog.Error("shop request failed", "error", err)
		web.Fail(w, 500, "internal_error")
	}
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

func product(p model.Product, balance int64) dto {
	return dto{"id": fmt.Sprint(p.ID), "name": p.Name, "description": p.Description, "price": fmt.Sprint(p.Price), "stock": p.Stock, "on_sale": p.OnSale, "photo_url": "/api/v1/files/products/" + p.Photo, "can_afford": balance >= int64(p.Price), "missing_points": fmt.Sprint(max(int64(p.Price)-max(balance, 0), 0))}
}
func order(o model.Order) dto {
	events := make([]dto, 0, len(o.Events))
	var issued *time.Time
	for _, e := range o.Events {
		events = append(events, dto{"status": e.Status, "revision": e.Revision, "occurred_at": e.At})
		if e.Status == "issued" {
			issued = &e.At
		}
	}
	return dto{"id": fmt.Sprint(o.ID), "order_id": fmt.Sprint(o.ID), "product_id": fmt.Sprint(o.ProductID), "product_name": o.ProductName, "student_name": o.StudentName, "group_number": o.Group, "student_id": fmt.Sprint(o.StudentID), "status": o.Last().Status, "revision": o.Last().Revision, "events": events, "pickup_code": o.Code, "purchase_price": fmt.Sprint(o.Price), "created_at": o.Created, "issued_at": issued, "return_deadline": o.Deadline}
}
func (h *Handler) products(showcase bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, err := page(r)
		if err != nil {
			fail(w, err)
			return
		}
		items, balance, err := h.shop.Products(r.Context(), web.UserID(r), showcase, p)
		if err != nil {
			fail(w, err)
			return
		}
		out := make([]dto, 0, len(items))
		for _, item := range items {
			out = append(out, product(item, balance))
		}
		web.JSON(w, 200, dto{"items": out, "page": p.Number, "page_size": p.Size})
	}
}
func multipartPhoto(r *http.Request, required bool) ([]byte, error) {
	if err := r.ParseMultipartForm(6 << 20); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return nil, model.ErrLarge
		}
		return nil, model.ErrValidation
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	f, _, err := r.FormFile("photo")
	if errors.Is(err, http.ErrMissingFile) && !required {
		return nil, nil
	}
	if err != nil {
		return nil, model.ErrValidation
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, (5<<20)+1))
	if len(data) > 5<<20 {
		return nil, model.ErrLarge
	}
	return data, err
}
func (h *Handler) createProduct(w http.ResponseWriter, r *http.Request) {
	photo, err := multipartPhoto(r, false)
	if err != nil {
		fail(w, err)
		return
	}
	price, e1 := strconv.ParseInt(r.FormValue("price"), 10, 32)
	stock, e2 := strconv.ParseInt(r.FormValue("stock"), 10, 32)
	onSale, e3 := strconv.ParseBool(r.FormValue("on_sale"))
	if e1 != nil || e2 != nil || e3 != nil {
		fail(w, model.ErrValidation)
		return
	}
	p, err := h.shop.CreateProduct(r.Context(), web.UserID(r), model.Product{Name: r.FormValue("name"), Description: r.FormValue("description"), Price: int32(price), Stock: int32(stock), OnSale: onSale}, photo)
	if err != nil {
		fail(w, err)
		return
	}
	web.JSON(w, 201, product(p, 0))
}
func (h *Handler) patch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
	var body struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Price       *int32  `json:"price,string"`
		Stock       *int32  `json:"stock"`
		Expected    *int32  `json:"expected_stock"`
		OnSale      *bool   `json:"on_sale"`
	}
	if err != nil || web.Decode(r, &body) != nil {
		fail(w, model.ErrValidation)
		return
	}
	p, err := h.shop.UpdateProduct(r.Context(), web.UserID(r), int32(id), model.Patch{Name: body.Name, Description: body.Description, Price: body.Price, Stock: body.Stock, ExpectedStock: body.Expected, OnSale: body.OnSale}, nil)
	if err != nil {
		fail(w, err)
		return
	}
	web.JSON(w, 200, product(p, 0))
}
func (h *Handler) setPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
	if err != nil {
		fail(w, model.ErrValidation)
		return
	}
	photo, err := multipartPhoto(r, true)
	if err != nil {
		fail(w, err)
		return
	}
	p, err := h.shop.UpdateProduct(r.Context(), web.UserID(r), int32(id), model.Patch{}, photo)
	if err != nil {
		fail(w, err)
		return
	}
	web.JSON(w, 200, product(p, 0))
}
func (h *Handler) photo(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "name")
	if key == "no-photo.png" {
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="100" viewBox="0 0 160 100"><rect width="160" height="100" fill="#eee"/><path d="M58 67l12-16 9 10 12-18 17 24z" fill="#a5a9ae"/></svg>`)
		return
	}
	obj, kind, err := h.photos.Open(r.Context(), key)
	if err != nil {
		fail(w, err)
		return
	}
	defer func() { _ = obj.Close() }()
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, obj)
}

var uuid = regexp.MustCompile(`^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$`)

func (h *Handler) purchase(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Product int32  `json:"product_id,string"`
		Price   int32  `json:"expected_price,string"`
		Key     string `json:"idempotency_key"`
	}
	if web.Decode(r, &body) != nil || !uuid.MatchString(body.Key) {
		fail(w, model.ErrValidation)
		return
	}
	result, err := h.shop.Purchase(r.Context(), web.UserID(r), body.Product, body.Price, body.Key)
	if err != nil {
		fail(w, err)
		return
	}
	status := 201
	if result.Repeated {
		status = 200
	}
	out := order(result.Order)
	out["operation_id"] = fmt.Sprint(result.Operation)
	web.JSON(w, status, out)
}
func (h *Handler) transition(to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
		if err != nil {
			fail(w, model.ErrValidation)
			return
		}
		var body struct {
			Key string `json:"idempotency_key"`
		}
		if to != "issued" && (web.Decode(r, &body) != nil || !uuid.MatchString(body.Key)) {
			fail(w, model.ErrValidation)
			return
		}
		result, err := h.shop.Transition(r.Context(), web.UserID(r), id, to, body.Key)
		if err != nil {
			fail(w, err)
			return
		}
		out := order(result.Order)
		if to != "cancelled" {
			out["can_issue"], out["can_return"] = h.shop.StaffActions(result.Order, web.UserID(r))
		}
		if result.Operation != 0 {
			out["operation_id"] = fmt.Sprint(result.Operation)
		}
		if !result.Repeated {
			slog.Info("order_"+to, "user_id", web.UserID(r), "order_id", id, "product_id", result.Order.ProductID, "ok", true)
		}
		web.JSON(w, 200, out)
	}
}
func (h *Handler) orders(w http.ResponseWriter, r *http.Request) {
	p, err := page(r)
	if err != nil {
		fail(w, err)
		return
	}
	items, err := h.shop.Orders(r.Context(), web.UserID(r), r.URL.Query().Get("status"), p)
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]dto, 0, len(items))
	for _, item := range items {
		out = append(out, order(item))
	}
	web.JSON(w, 200, dto{"items": out, "page": p.Number, "page_size": p.Size})
}
func (h *Handler) order(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		fail(w, model.ErrValidation)
		return
	}
	o, err := h.shop.MyOrder(r.Context(), web.UserID(r), id)
	if err != nil {
		fail(w, err)
		return
	}
	web.JSON(w, 200, order(o))
}
func (h *Handler) byCode(w http.ResponseWriter, r *http.Request) {
	o, err := h.shop.ByCode(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		slog.Info("order_opened_by_code", "user_id", web.UserID(r), "ok", false)
		fail(w, err)
		return
	}
	slog.Info("order_opened_by_code", "user_id", web.UserID(r), "order_id", o.ID, "ok", true)
	out := order(o)
	out["can_issue"], out["can_return"] = h.shop.StaffActions(o, web.UserID(r))
	web.JSON(w, 200, out)
}
