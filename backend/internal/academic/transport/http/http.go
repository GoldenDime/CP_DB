package httptransport

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	p "github.com/goldendime/it_project/backend/internal/points/pkg"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Handler struct{ Service *service.Service }

func (h Handler) Register(r chi.Router) {
	r.Get("/teacher/lessons", web.Require("teacher", h.lessons))
	r.Get("/teacher/lessons/{id}/attendance", web.Require("teacher", h.sheet(false)))
	r.Put("/teacher/lessons/{id}/attendance", web.Require("teacher", h.save(false)))
	r.Get("/admin/lessons/{id}/attendance", web.Require("admin", h.sheet(true)))
	r.Post("/admin/lessons/{id}/attendance-corrections", web.Require("admin", h.save(true)))
	r.Get("/student/balance", web.Require("student", h.balance))
	r.Get("/student/movements", web.Require("student", h.movements))
	r.Get("/student/attendance", web.Require("student", h.attendance))
}
func response(w http.ResponseWriter, data any, err error) {
	if err == nil {
		web.JSON(w, 200, data)
		return
	}
	var problem a.Problem
	switch {
	case errors.As(err, &problem):
		web.Fail(w, problem.Status, problem.Code)
	case errors.Is(err, p.ErrSelf):
		web.Fail(w, 409, "self_award")
	case errors.Is(err, p.ErrConflict):
		web.Fail(w, 409, "idempotency_conflict")
	case errors.Is(err, p.ErrInvalid):
		web.Fail(w, 409, "invalid_operation")
	case errors.Is(err, a.ErrMissing):
		web.Fail(w, 404, "not_found")
	case errors.Is(err, context.DeadlineExceeded):
		web.Fail(w, 503, "db_timeout")
	default:
		slog.Error("academic_request_failed", "error", err)
		web.Fail(w, 500, "internal")
	}
}
func id(r *http.Request) (int64, error) {
	v, e := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if e != nil || v <= 0 {
		return 0, a.Problem{Status: 422, Code: "validation_error"}
	}
	return v, nil
}
func (h Handler) date(r *http.Request, key string) (time.Time, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return time.Time{}, nil
	}
	v, err := time.ParseInLocation(time.DateOnly, s, h.Service.Location)
	if err != nil {
		return v, a.Problem{Status: 422, Code: "validation_error"}
	}
	return v, nil
}
func (h Handler) lessons(w http.ResponseWriter, r *http.Request) {
	d, e := h.date(r, "date")
	if e != nil {
		response(w, nil, e)
		return
	}
	out, e := h.Service.Lessons(r.Context(), web.UserID(r), d)
	response(w, map[string]any{"items": out}, e)
}
func (h Handler) sheet(admin bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, e := id(r)
		if e != nil {
			response(w, nil, e)
			return
		}
		out, e := h.Service.Sheet(r.Context(), n, web.UserID(r), admin)
		response(w, out, e)
	}
}
func (h Handler) save(admin bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, e := id(r)
		if e != nil {
			response(w, nil, e)
			return
		}
		var b a.Batch
		var c *a.Correction
		if admin {
			c = &a.Correction{}
			e = web.Decode(r, c)
			b = a.Batch{Version: c.Version, Marks: []a.Mark{c.Mark}}
		} else {
			e = web.Decode(r, &b)
		}
		if e != nil {
			web.Fail(w, 400, "bad_request")
			return
		}
		out, e := h.Service.Save(r.Context(), n, web.UserID(r), b, c)
		response(w, out, e)
	}
}
func (h Handler) balance(w http.ResponseWriter, r *http.Request) {
	out, e := h.Service.Balance(r.Context(), web.UserID(r))
	response(w, out, e)
}
func (h Handler) movements(w http.ResponseWriter, r *http.Request) {
	from, e := h.date(r, "from")
	if e != nil {
		response(w, nil, e)
		return
	}
	to, e := h.date(r, "to")
	if e != nil {
		response(w, nil, e)
		return
	}
	page, size := 1, 50
	if s := r.URL.Query().Get("page"); s != "" {
		page, e = strconv.Atoi(s)
	}
	if e == nil {
		if s := r.URL.Query().Get("page_size"); s != "" {
			size, e = strconv.Atoi(s)
		}
	}
	if e != nil {
		web.Fail(w, 422, "validation_error")
		return
	}
	out, e := h.Service.Movements(r.Context(), web.UserID(r), from, to, r.URL.Query().Get("kind"), page, size)
	response(w, out, e)
}
func (h Handler) attendance(w http.ResponseWriter, r *http.Request) {
	from, e := h.date(r, "from")
	if e != nil {
		response(w, nil, e)
		return
	}
	to, e := h.date(r, "to")
	if e != nil {
		response(w, nil, e)
		return
	}
	out, e := h.Service.Attendance(r.Context(), web.UserID(r), from, to)
	response(w, out, e)
}
