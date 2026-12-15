// Package httptransport предоставляет студенту доступ к своему счёту.
package httptransport

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/points/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

// Service включает только чтение. Ручки для произвольного начисления баллов нет.
type Service interface {
	// GetBalance возвращает текущий баланс студента для показа без блокировки счёта.
	GetBalance(ctx context.Context, studentID int64) (points.Balance, error)

	// GetMovements возвращает страницу истории операций студента и общее число операций по фильтру.
	GetMovements(context.Context, points.GetMovementsParams) (points.Movements, error)
}

type Handler struct {
	service Service
}

// New подключает сервис баллов к HTTP.
func New(service Service) *Handler {
	return &Handler{service: service}
}

// Register ограничивает оба маршрута пользователями с профилем студента.
func (h *Handler) Register(r chi.Router) {
	r.Get("/student/balance", web.Require("student", web.Handle(http.StatusOK, h.getBalance, writeError)))
	r.Get("/student/movements", web.Require("student", web.Handle(http.StatusOK, h.getMovements, writeError)))
}

func (h *Handler) getBalance(r *http.Request) (any, error) {
	return h.service.GetBalance(r.Context(), web.UserID(r))
}

func (h *Handler) getMovements(r *http.Request) (any, error) {
	query := r.URL.Query()
	from, err := parseDate(query.Get("from"))
	if err != nil {
		return nil, points.ErrValidation
	}

	to, err := parseDate(query.Get("to"))
	if err != nil {
		return nil, points.ErrValidation
	}

	page, err := web.OptionalInt(r, "page")
	if err != nil {
		return nil, points.ErrValidation
	}

	size, err := web.OptionalInt(r, "page_size")
	if err != nil {
		return nil, points.ErrValidation
	}

	return h.service.GetMovements(r.Context(), points.GetMovementsParams{
		StudentID: web.UserID(r),
		From:      from,
		To:        to,
		Kind:      query.Get("kind"),
		Page:      cmp.Or(page, 1),
		Size:      cmp.Or(size, 50),
	})
}

func parseDate(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}

	// Здесь проверяем календарную дату. Границы дня по Москве задаёт запрос истории.
	return time.Parse(time.DateOnly, raw)
}

func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, points.ErrValidation):
		web.Fail(w, http.StatusUnprocessableEntity, "validation_error")
	case errors.Is(err, points.ErrMissing):
		web.Fail(w, http.StatusNotFound, "not_found")
	case errors.Is(err, points.ErrBusy):
		web.Fail(w, http.StatusServiceUnavailable, "busy_retry")
	case errors.Is(err, points.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		web.Fail(w, http.StatusServiceUnavailable, "db_timeout")
	default:
		web.InternalError(w)
	}
}
