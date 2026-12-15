package adminhttp

import (
	"net/http"
	"time"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/internal/admin/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func (h Handler) report(name string) web.Action {
	return func(r *http.Request) (any, error) {
		q, page, err := reportQuery(r, name)
		if err != nil {
			return nil, err
		}

		rows, err := h.Service.Report(r.Context(), web.UserID(r), name, q)
		if err != nil {
			return nil, err
		}

		// Семестровая сводка состоит из одной строки и выдаётся без пагинации.
		if name == service.ReportSemester {
			if len(rows) != 1 {
				return nil, admin.ErrMissing
			}
			return rows[0], nil
		}

		return listResponse{Items: rows, Page: page, PageSize: q.Limit}, nil
	}
}

func (h Handler) refreshAttendance(r *http.Request) (any, error) {
	at, err := h.Service.RefreshAttendance(r.Context(), web.UserID(r))
	return map[string]time.Time{"refreshed_at": at}, err
}

// Для сводки даты обязательны. Другие отчёты без дат охватывают последний год.
func reportQuery(r *http.Request, name string) (admin.ReportQuery, int, error) {
	v := r.URL.Query()
	q := admin.ReportQuery{Sort: v.Get("sort")}
	date := func(param string, fallback time.Time) (time.Time, error) {
		raw := v.Get(param)
		if raw == "" {
			return fallback, nil
		}

		t, err := time.Parse(time.DateOnly, raw)
		if err != nil {
			return time.Time{}, web.Invalid(param)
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
		return q, 0, web.Invalid("order")
	}

	if q.GroupID, err = web.OptionalInt(r, "group_id"); err != nil {
		return q, 0, err
	}
	if q.MinMarks, err = web.OptionalInt(r, "min_marks"); err != nil {
		return q, 0, err
	}
	if v.Get("min_marks") == "" {
		q.MinMarks = 20
	}

	page, limit, err := pagination(r)
	if err != nil {
		return q, 0, err
	}

	q.Limit = limit
	q.Offset = (page - 1) * limit
	return q, page, nil
}
