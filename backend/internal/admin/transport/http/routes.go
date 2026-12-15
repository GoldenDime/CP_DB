package adminhttp

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/internal/admin/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Handler struct {
	Service *service.Service
}

// Register подключает административные маршруты с обязательной проверкой роли до разбора тела.
func (h Handler) Register(r chi.Router) {
	for _, kind := range []string{"users", "teachers", "parameters", "audit", "time-slots"} {
		r.Get("/admin/"+kind, handle(http.StatusOK, h.list(kind)))
	}

	for _, name := range []string{service.ReportSemester, service.ReportGroupRanking, service.ReportAttendanceMonthly} {
		r.Get("/admin/reports/"+name, handle(http.StatusOK, h.report(name)))
	}

	r.Post("/admin/reports/attendance-monthly/refresh", handle(http.StatusOK, h.refreshAttendance))

	r.Post("/admin/teachers", handle(http.StatusCreated, h.createTeacher))
	r.Put("/admin/teachers/{id}/account", handle(http.StatusOK, withID(h.bindTeacher)))
	r.Post("/admin/teachers/{id}/temporary-password", handle(http.StatusOK, withID(h.temporaryPassword)))

	r.Put("/admin/users/{id}/roles/{code}", handle(http.StatusOK, withID(h.grantRole)))
	r.Delete("/admin/users/{id}/roles/{code}", handle(http.StatusNoContent, withID(h.revokeRole)))
	r.Post("/admin/users/{id}/deactivate", handle(http.StatusOK, withID(h.deactivate)))
	r.Post("/admin/users/{id}/anonymize", handle(http.StatusOK, withID(h.anonymize)))

	r.Put("/admin/students/{id}/group", handle(http.StatusOK, withID(h.moveStudent)))
	r.Post("/admin/groups/promote", handle(http.StatusOK, h.promoteGroups))
	r.Put("/admin/parameters/{code}", handle(http.StatusOK, h.setParameter))
	r.Post("/admin/time-slots", handle(http.StatusCreated, h.createSlot))
	r.Put("/admin/time-slots/{id}", handle(http.StatusOK, withID(h.updateSlot)))
}

func handle(status int, action web.Action) http.HandlerFunc {
	return web.Require("admin", web.Handle(status, action, writeError))
}

func withID(fn func(*http.Request, int64) (any, error)) web.Action {
	return func(r *http.Request) (any, error) {
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
		if err != nil || id <= 0 {
			return nil, web.Invalid("id")
		}

		return fn(r, id)
	}
}

type listResponse struct {
	Items    admin.Rows `json:"items"`
	Page     int        `json:"page"`
	PageSize int        `json:"page_size"`
}

func (h Handler) list(kind string) web.Action {
	return func(r *http.Request) (any, error) {
		page, limit, err := pagination(r)
		if err != nil {
			return nil, err
		}

		// В справочниках прежний API относит превышение размера страницы к полю page.
		if limit > 100 {
			return nil, web.Invalid("page")
		}

		q := r.URL.Query()
		filter := admin.Filter{
			Search: q.Get("q"),
			Table:  q.Get("table_name"),
			Record: q.Get("record_id"),
			Action: q.Get("action"),
			Offset: (page - 1) * limit,
			Limit:  limit,
		}
		rows, err := h.Service.List(r.Context(), web.UserID(r), kind, filter)
		return listResponse{Items: rows, Page: page, PageSize: limit}, err
	}
}

func pagination(r *http.Request) (int, int, error) {
	page, err := web.OptionalInt(r, "page")
	if err != nil {
		return 0, 0, err
	}

	limit, err := web.OptionalInt(r, "page_size")
	if err != nil {
		return 0, 0, err
	}
	if page == 0 {
		page = 1
	}
	if limit == 0 {
		limit = 50
	}

	if page > 10_000_000 {
		return 0, 0, web.Invalid("page")
	}

	return page, limit, nil
}
