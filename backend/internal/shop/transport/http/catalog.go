package transport

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func product(p model.Product, balance int64) dto {
	return dto{
		"id":             fmt.Sprint(p.ID),
		"name":           p.Name,
		"description":    p.Description,
		"price":          fmt.Sprint(p.Price),
		"stock":          p.Stock,
		"on_sale":        p.OnSale,
		"photo_url":      "/api/v1/files/products/" + p.Photo,
		"can_afford":     balance >= int64(p.Price),
		"missing_points": fmt.Sprint(max(int64(p.Price)-max(balance, 0), 0)),
	}
}

func (h *Handler) showcase(w http.ResponseWriter, r *http.Request) {
	p, err := page(r)
	if err != nil {
		fail(w, err)
		return
	}

	items, balance, err := h.shop.Showcase(r.Context(), web.UserID(r), p)
	if err != nil {
		fail(w, err)
		return
	}

	writeProducts(w, items, balance, p)
}

func (h *Handler) products(w http.ResponseWriter, r *http.Request) {
	p, err := page(r)
	if err != nil {
		fail(w, err)
		return
	}

	items, err := h.shop.Products(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}

	writeProducts(w, items, 0, p)
}

func writeProducts(w http.ResponseWriter, items []model.Product, balance int64, p model.Page) {
	out := make([]dto, 0, len(items))
	for _, item := range items {
		out = append(out, product(item, balance))
	}

	web.JSON(w, http.StatusOK, dto{"items": out, "page": p.Number, "page_size": p.Size})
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

	p, err := h.shop.CreateProduct(r.Context(), web.UserID(r), model.Product{
		Name: r.FormValue("name"), Description: r.FormValue("description"),
		Price: int32(price),
		Stock: int32(stock), OnSale: onSale,
	}, photo)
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

	p, err := h.shop.UpdateProduct(r.Context(), service.UpdateProductParams{
		ActorID: web.UserID(r), ProductID: int32(id),
		Patch: model.Patch{
			Name: body.Name, Description: body.Description,
			Price: body.Price,
			Stock: body.Stock, ExpectedStock: body.Expected, OnSale: body.OnSale,
		},
	})
	if err != nil {
		fail(w, err)
		return
	}

	web.JSON(w, 200, product(p, 0))
}
