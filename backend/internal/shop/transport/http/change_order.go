package transport

import (
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func (h *Handler) issueOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		fail(w, model.ErrValidation)
		return
	}

	result, err := h.shop.IssueOrder(r.Context(), service.IssueOrderParams{ActorID: web.UserID(r), OrderID: id})
	if err != nil {
		fail(w, err)
		return
	}

	h.writeChange(w, r, result, model.Issued)
}

func compensationParams(r *http.Request) (service.CompensationParams, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var body struct {
		Key string `json:"idempotency_key"`
	}
	if err != nil || web.Decode(r, &body) != nil || !uuid.MatchString(body.Key) {
		return service.CompensationParams{}, model.ErrValidation
	}

	return service.CompensationParams{ActorID: web.UserID(r), OrderID: id, Key: body.Key}, nil
}

func (h *Handler) cancelOrder(w http.ResponseWriter, r *http.Request) {
	p, err := compensationParams(r)
	if err != nil {
		fail(w, err)
		return
	}

	result, err := h.shop.CancelOrder(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}

	h.writeChange(w, r, result, model.Cancelled)
}

func (h *Handler) returnOrder(w http.ResponseWriter, r *http.Request) {
	p, err := compensationParams(r)
	if err != nil {
		fail(w, err)
		return
	}

	result, err := h.shop.ReturnOrder(r.Context(), p)
	if err != nil {
		fail(w, err)
		return
	}

	h.writeChange(w, r, result, model.Returned)
}

func (h *Handler) writeChange(w http.ResponseWriter, r *http.Request, result service.Result, status string) {
	out := order(result.Order)
	if status != model.Cancelled {
		out["can_issue"], out["can_return"] = h.shop.StaffActions(result.Order, web.UserID(r))
	}
	if result.Operation != 0 {
		out["operation_id"] = fmt.Sprint(result.Operation)
	}
	if !result.Repeated {
		slog.Info("order_"+status, "user_id", web.UserID(r), "order_id", result.Order.ID, "product_id", result.Order.ProductID, "ok", true)
	}

	web.JSON(w, http.StatusOK, out)
}
