package adminhttp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/internal/admin/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

func TestBP3RoleCheckedBeforeInput(t *testing.T) {
	r := chi.NewRouter()
	h := Handler{Service: service.New(nil, nil)}
	h.Register(r)
	for _, tt := range []struct {
		role, path, body string
		want             int
		fragment         string
	}{
		{"student", "/admin/teachers", "{", 403, "forbidden"},
		{"admin", "/admin/teachers", "{", 400, "bad_request"},
		{"admin", "/admin/users/1/deactivate", `{"reason":"a@example.test"}`, 422, "reason"},
		{"admin", "/admin/time-slots", `{"slot_no":5,"starts_at":"09:00","ends_at":"08:00"}`, 422, "ends_at"},
	} {
		req := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(tt.body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, web.WithUser(req, 1, []string{tt.role}, false))
		if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.fragment) {
			t.Errorf("%s: %d %s", tt.path, rec.Code, rec.Body.String())
		}
	}
}

func TestAdminErrorMapping(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{admin.ErrUserDisabled, 409},
		{admin.ErrPasswordDisabled, 403},
		{admin.ErrSlotExists, 409},
		{admin.ErrTimeout, 503},
	} {
		rec := httptest.NewRecorder()
		writeError(rec, fmt.Errorf("private: %w", tt.err))
		got := rec.Body.String()
		if rec.Code != tt.want || !strings.Contains(got, tt.err.Error()) || strings.Contains(got, "private") {
			t.Errorf("%v: %d %s", tt.err, rec.Code, got)
		}
	}
}
