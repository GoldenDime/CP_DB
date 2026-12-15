package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type sheetService struct {
	Service
	lesson, actor int64
	batch         a.Batch
	err           error
}

func (s *sheetService) SubmitAttendance(_ context.Context, lesson, actor int64, batch a.Batch) (a.Sheet, error) {
	s.lesson, s.actor, s.batch = lesson, actor, batch
	return a.Sheet{LessonID: lesson, Version: 1, Marks: []a.RosterRow{}}, s.err
}

func TestBP2_BP7_SubmitAttendanceHTTP(t *testing.T) {
	const body = `{"expected_version":"0","marks":[]}`
	for _, tc := range []struct {
		name, role, body string
		err              error
		status           int
		code             string
	}{
		{"сначала проверяем роль", "admin", "{", nil, 403, "forbidden"},
		{"версия должна быть строкой", "teacher", `{"expected_version":0,"marks":[]}`, nil, 400, "bad_request"},
		{"устаревшая ревизия", "teacher", body, a.ErrRevision, 409, "attendance_revision_conflict"},
		{"состав изменился", "teacher", body, a.ErrRoster, 409, "attendance_roster_conflict"},
		{"пустая ведомость", "teacher", body, nil, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &sheetService{err: tc.err}
			router := chi.NewRouter()
			New(svc, time.UTC).Register(router)
			req := httptest.NewRequest(http.MethodPut, "/teacher/lessons/31/attendance", strings.NewReader(tc.body))
			req = web.WithUser(req, 42, []string{tc.role}, false)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}

			if tc.code != "" {
				if !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
					t.Fatal(rec.Body.String())
				}
				if tc.err == nil && svc.actor != 0 {
					t.Fatal("service called before validation")
				}

				return
			}

			if svc.actor != 42 || svc.lesson != 31 || svc.batch.Version == nil || *svc.batch.Version != 0 || svc.batch.Marks == nil || len(svc.batch.Marks) != 0 {
				t.Fatalf("service arguments: %+v", svc)
			}

			var sheet a.Sheet
			if err := json.Unmarshal(rec.Body.Bytes(), &sheet); err != nil || sheet.LessonID != 31 || sheet.Version != 1 || sheet.Marks == nil {
				t.Fatalf("response: %s, error: %v", rec.Body.String(), err)
			}
		})
	}
}
