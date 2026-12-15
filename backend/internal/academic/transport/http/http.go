// Package httptransport предоставляет расписание, ведомости и статистику.
package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/points/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Service interface {
	// Lessons возвращает расписание за день и признак доступности каждой ведомости для правки.
	Lessons(ctx context.Context, actorID int64, date time.Time) ([]a.Lesson, error)

	// Sheet возвращает ведомость преподавателю занятия или администратору с учётом прав на
	// редактирование.
	Sheet(ctx context.Context, lessonID, actorID int64, admin bool) (a.Sheet, error)

	// SubmitAttendance проверяет версию и состав ведомости, сохраняет все отметки и проводит изменения
	// баллов.
	SubmitAttendance(ctx context.Context, lessonID, actorID int64, batch a.Batch) (a.Sheet, error)

	// CorrectAttendance исправляет одну отметку от имени администратора и передаёт причину в аудит.
	CorrectAttendance(ctx context.Context, lessonID, actorID int64, correction a.Correction) (a.Sheet, error)

	// Attendance рассчитывает посещаемость студента за выбранный период.
	Attendance(ctx context.Context, studentID int64, from, to time.Time) (a.Attendance, error)
}

type Handler struct {
	service  Service
	location *time.Location
}

func New(service Service, location *time.Location) *Handler {
	return &Handler{service: service, location: location}
}

func (h *Handler) Register(r chi.Router) {
	handle := func(role string, action web.Action) http.HandlerFunc {
		return web.Require(role, web.Handle(http.StatusOK, action, writeError))
	}
	r.Get("/teacher/lessons", handle("teacher", h.lessons))
	r.Get("/teacher/lessons/{id}/attendance", handle("teacher", h.sheet(false)))
	r.Put("/teacher/lessons/{id}/attendance", handle("teacher", h.submitAttendance))
	r.Get("/admin/lessons/{id}/attendance", handle("admin", h.sheet(true)))
	r.Post("/admin/lessons/{id}/attendance-corrections", handle("admin", h.correctAttendance))
	r.Get("/student/attendance", handle("student", h.attendance))
}

func lessonID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, a.ErrValidation
	}

	return id, nil
}

func (h *Handler) date(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}

	date, err := time.ParseInLocation(time.DateOnly, raw, h.location)
	if err != nil {
		return time.Time{}, a.ErrValidation
	}

	return date, nil
}

func (h *Handler) lessons(r *http.Request) (any, error) {
	date, err := h.date(r.URL.Query().Get("date"))
	if err != nil {
		return nil, err
	}

	items, err := h.service.Lessons(r.Context(), web.UserID(r), date)
	return map[string]any{"items": items}, err
}

func (h *Handler) sheet(admin bool) web.Action {
	return func(r *http.Request) (any, error) {
		id, err := lessonID(r)
		if err != nil {
			return nil, err
		}

		return h.service.Sheet(r.Context(), id, web.UserID(r), admin)
	}
}

func (h *Handler) submitAttendance(r *http.Request) (any, error) {
	id, err := lessonID(r)
	if err != nil {
		return nil, err
	}

	batch, err := web.Body[a.Batch](r)
	if err != nil {
		return nil, err
	}

	return h.service.SubmitAttendance(r.Context(), id, web.UserID(r), batch)
}

func (h *Handler) correctAttendance(r *http.Request) (any, error) {
	id, err := lessonID(r)
	if err != nil {
		return nil, err
	}

	correction, err := web.Body[a.Correction](r)
	if err != nil {
		return nil, err
	}

	return h.service.CorrectAttendance(r.Context(), id, web.UserID(r), correction)
}

func (h *Handler) attendance(r *http.Request) (any, error) {
	query := r.URL.Query()
	from, err := h.date(query.Get("from"))
	if err != nil {
		return nil, err
	}

	to, err := h.date(query.Get("to"))
	if err != nil {
		return nil, err
	}

	return h.service.Attendance(r.Context(), web.UserID(r), from, to)
}

func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, a.ErrValidation):
		web.Fail(w, 422, "validation_error")
	case errors.Is(err, a.ErrForbidden):
		web.Fail(w, 403, "forbidden")
	case errors.Is(err, a.ErrUnlinked):
		web.Fail(w, 403, "schedule_not_linked")
	case errors.Is(err, a.ErrRevision):
		web.Fail(w, 409, "attendance_revision_conflict")
	case errors.Is(err, a.ErrRoster):
		web.Fail(w, 409, "attendance_roster_conflict")
	case errors.Is(err, a.ErrNotOpen):
		web.Fail(w, 409, "attendance_not_open")
	case errors.Is(err, a.ErrLocked):
		web.Fail(w, 409, "attendance_locked")
	case errors.Is(err, a.ErrGroup):
		web.Fail(w, 422, "student_not_in_lesson")
	case errors.Is(err, a.ErrAmount):
		web.Fail(w, 422, "amount_required")
	case errors.Is(err, points.ErrMissing):
		web.Fail(w, 422, "student_required")
	case errors.Is(err, points.ErrSelf):
		web.Fail(w, 409, "self_award")
	case errors.Is(err, points.ErrConflict):
		web.Fail(w, 409, "idempotency_conflict")
	case errors.Is(err, points.ErrInvalid):
		web.Fail(w, 409, "invalid_operation")
	case errors.Is(err, a.ErrMissing):
		web.Fail(w, 404, "not_found")
	case errors.Is(err, a.ErrRetry):
		web.Fail(w, 503, "busy_retry")
	case errors.Is(err, a.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		web.Fail(w, 503, "db_timeout")
	default:
		web.InternalError(w)
	}
}
