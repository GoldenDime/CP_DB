package transport

import (
	"fmt"
	"net/http"
	"regexp"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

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

	result, err := h.shop.Purchase(r.Context(), service.PurchaseParams{
		StudentID: web.UserID(r), ProductID: body.Product, ExpectedPrice: body.Price, Key: body.Key,
	})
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
