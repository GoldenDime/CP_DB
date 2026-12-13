package transport

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	d "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
	"github.com/goldendime/it_project/backend/internal/accounts/admin/service"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	h "github.com/goldendime/it_project/backend/internal/accounts/transport"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Handler struct{ Svc *service.Service }
type reasonInput struct {
	Reason string `json:"reason"`
}

func idParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, a.Invalid("id")
	}
	return id, nil
}
func withID(f func(*http.Request, int64, int64) (any, error)) h.Action {
	return func(r *http.Request) (any, error) {
		id, err := idParam(r)
		if err != nil {
			return nil, err
		}
		return f(r, web.UserID(r), id)
	}
}
func (s Handler) Register(r chi.Router) {
	register := func(status int, fn h.Action) http.HandlerFunc { return web.Require("admin", h.Handle(status, fn)) }
	for _, kind := range []string{"users", "teachers", "parameters", "audit", "time-slots"} {
		r.Get("/admin/"+kind, register(200, func(r *http.Request) (any, error) {
			q := r.URL.Query()
			page, err := h.OptionalInt(r, "page")
			if err != nil {
				return nil, err
			}
			limit, err := h.OptionalInt(r, "page_size")
			if err != nil {
				return nil, err
			}
			if page == 0 {
				page = 1
			}
			if limit == 0 {
				limit = 50
			}
			if page > 10000000 || limit > 100 {
				return nil, a.Invalid("page")
			}
			res, err := s.Svc.List(r.Context(), web.UserID(r), kind, d.Filter{Search: q.Get("q"), Table: q.Get("table_name"), Record: q.Get("record_id"), Action: q.Get("action"), Offset: (page - 1) * limit, Limit: limit})
			return map[string]any{"items": res, "page": page, "page_size": limit}, err
		}))
	}
	for _, name := range []string{service.ReportSemester, service.ReportGroupRanking, service.ReportAttendanceMonthly} {
		r.Get("/admin/reports/"+name, register(200, func(r *http.Request) (any, error) {
			q, page, err := reportQuery(r, name)
			if err != nil {
				return nil, err
			}
			res, err := s.Svc.Report(r.Context(), web.UserID(r), name, q)
			if err != nil {
				return nil, err
			}
			if name == service.ReportSemester {
				if len(res) != 1 {
					return nil, a.ErrMissing
				}
				return res[0], nil
			}
			return map[string]any{"items": res, "page": page, "page_size": q.Limit}, nil
		}))
	}
	r.Post("/admin/reports/attendance-monthly/refresh", register(200, func(r *http.Request) (any, error) {
		at, err := s.Svc.RefreshAttendance(r.Context(), web.UserID(r))
		return map[string]any{"refreshed_at": at}, err
	}))
	r.Post("/admin/teachers", register(201, func(r *http.Request) (any, error) {
		in, err := h.Body[d.NewTeacher](r)
		if err != nil {
			return nil, err
		}
		return s.Svc.CreateTeacher(r.Context(), web.UserID(r), in)
	}))
	r.Put("/admin/teachers/{id}/account", register(200, withID(func(r *http.Request, actor, id int64) (any, error) {
		in, err := h.Body[struct {
			UserID int64  `json:"user_id,string"`
			Reason string `json:"reason"`
		}](r)
		if err != nil {
			return nil, err
		}
		return map[string]any{"user_id": a.ID(in.UserID), "teacher_id": a.ID(id)}, s.Svc.Bind(r.Context(), actor, id, in.UserID, in.Reason)
	})))
	r.Post("/admin/teachers/{id}/temporary-password", register(200, withID(func(r *http.Request, actor, id int64) (any, error) {
		in, err := h.Body[reasonInput](r)
		if err != nil {
			return nil, err
		}
		return s.Svc.TemporaryPassword(r.Context(), actor, id, in.Reason)
	})))
	role := func(assign bool) h.Action {
		return withID(func(r *http.Request, actor, id int64) (any, error) {
			code := chi.URLParam(r, "code")
			return map[string]any{"role": code, "user_id": a.ID(id)}, s.Svc.Role(r.Context(), actor, id, code, assign)
		})
	}
	r.Put("/admin/users/{id}/roles/{code}", register(200, role(true)))
	r.Delete("/admin/users/{id}/roles/{code}", register(204, role(false)))
	r.Put("/admin/parameters/{code}", register(200, func(r *http.Request) (any, error) {
		in, err := h.Body[struct {
			Value string `json:"value"`
		}](r)
		if err != nil {
			return nil, err
		}
		code := chi.URLParam(r, "code")
		return map[string]any{"code": code, "value": in.Value}, s.Svc.Parameter(r.Context(), web.UserID(r), code, in.Value)
	}))
	r.Put("/admin/students/{id}/group", register(200, withID(func(r *http.Request, actor, id int64) (any, error) {
		in, err := h.Body[struct {
			Group  int    `json:"group_id,string"`
			Reason string `json:"reason"`
		}](r)
		if err != nil {
			return nil, err
		}
		return a.Enrollment{StudentID: id, GroupID: in.Group}, s.Svc.Move(r.Context(), actor, id, in.Group, in.Reason)
	})))
	for _, op := range []string{"deactivate", "anonymize"} {
		r.Post("/admin/users/{id}/"+op, register(200, withID(func(r *http.Request, actor, id int64) (any, error) {
			in, err := h.Body[reasonInput](r)
			if err != nil {
				return nil, err
			}
			if op == "deactivate" {
				err = s.Svc.Deactivate(r.Context(), actor, id, in.Reason)
			} else {
				err = s.Svc.Anonymize(r.Context(), actor, id, in.Reason)
			}
			return map[string]string{"user_id": a.ID(id)}, err
		})))
	}
	r.Post("/admin/groups/promote", register(200, func(r *http.Request) (any, error) {
		in, err := h.Body[struct {
			Mapping []d.GroupChange `json:"mapping"`
			Reason  string          `json:"reason"`
		}](r)
		if err != nil {
			return nil, err
		}
		return map[string]int{"groups": len(in.Mapping)}, s.Svc.Promote(r.Context(), web.UserID(r), in.Mapping, in.Reason)
	}))
	r.Post("/admin/time-slots", register(201, func(r *http.Request) (any, error) {
		in, err := h.Body[d.Slot](r)
		if err != nil {
			return nil, err
		}
		return in, s.Svc.Slot(r.Context(), web.UserID(r), in, true)
	}))
	r.Put("/admin/time-slots/{id}", register(200, withID(func(r *http.Request, actor, id int64) (any, error) {
		in, err := h.Body[d.Slot](r)
		if err != nil {
			return nil, err
		}
		if in.Number != 0 && in.Number != int(id) {
			return nil, a.Invalid("slot_no")
		}
		in.Number = int(id)
		return in, s.Svc.Slot(r.Context(), actor, in, false)
	})))
}

// reportQuery reads report parameters. Without dates the semester report is rejected,
// the other reports cover the last year.
func reportQuery(r *http.Request, name string) (d.ReportQuery, int, error) {
	v := r.URL.Query()
	q := d.ReportQuery{Sort: v.Get("sort")}
	date := func(param string, fallback time.Time) (time.Time, error) {
		raw := v.Get(param)
		if raw == "" {
			return fallback, nil
		}
		t, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			return time.Time{}, a.Invalid(param)
		}
		return t, nil
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	var from, to time.Time
	if name != service.ReportSemester {
		from, to = today.AddDate(-1, 0, 0), today.AddDate(0, 0, 1)
	}
	var err error
	if q.From, err = date("starts_on", from); err != nil {
		return q, 0, err
	}
	if q.To, err = date("ends_on", to); err != nil {
		return q, 0, err
	}
	switch v.Get("order") {
	case "", "asc":
	case "desc":
		q.Desc = true
	default:
		return q, 0, a.Invalid("order")
	}
	if q.GroupID, err = h.OptionalInt(r, "group_id"); err != nil {
		return q, 0, err
	}
	if q.MinMarks, err = h.OptionalInt(r, "min_marks"); err != nil {
		return q, 0, err
	}
	if v.Get("min_marks") == "" {
		q.MinMarks = 20
	}
	page, err := h.OptionalInt(r, "page")
	if err != nil {
		return q, 0, err
	}
	if q.Limit, err = h.OptionalInt(r, "page_size"); err != nil {
		return q, 0, err
	}
	if page == 0 {
		page = 1
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if page > 10000000 {
		return q, 0, a.Invalid("page")
	}
	q.Offset = (page - 1) * q.Limit
	return q, page, nil
}
