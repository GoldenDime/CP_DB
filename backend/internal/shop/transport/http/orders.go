package transport

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func order(o model.Order) dto {
	events := make([]dto, 0, len(o.Events))
	var issued *time.Time
	for _, e := range o.Events {
		events = append(events, dto{
			"status":      e.Status,
			"revision":    e.Revision,
			"occurred_at": e.At,
		})
		if e.Status == model.Issued {
			issued = &e.At
		}
	}

	return dto{
		"id":              fmt.Sprint(o.ID),
		"order_id":        fmt.Sprint(o.ID),
		"product_id":      fmt.Sprint(o.ProductID),
		"product_name":    o.ProductName,
		"student_name":    o.StudentName,
		"group_number":    o.Group,
		"student_id":      fmt.Sprint(o.StudentID),
		"status":          o.Last().Status,
		"revision":        o.Last().Revision,
		"events":          events,
		"pickup_code":     o.Code,
		"purchase_price":  fmt.Sprint(o.Price),
		"created_at":      o.Created,
		"issued_at":       issued,
		"return_deadline": o.Deadline,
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
