package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/points/model"
	"github.com/goldendime/it_project/backend/internal/points/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type readStore struct {
	service.Repository
	balance points.Balance
	student int64
	params  points.GetMovementsParams
	items   []points.Movement
	err     error
}

func (s *readStore) GetBalance(_ context.Context, studentID int64) (points.Balance, error) {
	s.student = studentID
	return s.balance, s.err
}

func (s *readStore) GetMovements(_ context.Context, p points.GetMovementsParams) (points.Movements, error) {
	s.params = p
	return points.Movements{Items: s.items, Total: int64(len(s.items)), Page: p.Page, Size: p.Size}, s.err
}

func request(t *testing.T, store *readStore, path string, userID int64, student bool, wantCode int) map[string]any {
	t.Helper()
	router := chi.NewRouter()
	New(service.New(store)).Register(router)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if userID > 0 {
		req = web.WithUser(req, userID, nil, student)
	}

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	if recorder.Code != wantCode {
		t.Fatalf("%s: expected %d, got %d: %s", path, wantCode, recorder.Code, recorder.Body.String())
	}

	var result map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}

	return result
}

func TestBP6_StudentRoutesRequireOwnProfile(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/student/balance", "/student/movements"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()

			store := &readStore{}
			request(t, store, path, 0, false, http.StatusUnauthorized)
			request(t, store, path, 8, false, http.StatusForbidden)
			if store.student != 0 || store.params.StudentID != 0 {
				t.Fatal("student records read without access")
			}
		})
	}
}

func TestBP22_GetBalanceEncodesDebtAndNull(t *testing.T) {
	t.Parallel()

	store := &readStore{balance: points.Balance{
		Balance: -10, Debt: 10, Updated: time.Date(2026, 12, 15, 23, 0, 0, 0, time.UTC),
	}}
	result := request(t, store, "/student/balance?student_id=9", 8, true, http.StatusOK)
	want := map[string]any{
		"balance": "-10", "available": "0", "debt": "10",
		"updated_at": "2026-12-15T23:00:00Z", "checked_at": nil,
	}
	if store.student != 8 || !reflect.DeepEqual(result, want) {
		t.Fatalf("student %d, response %+v", store.student, result)
	}
}

func TestBP22_GetMovementsFiltersAndResponse(t *testing.T) {
	t.Parallel()

	store := &readStore{items: []points.Movement{}}
	result := request(t, store, "/student/movements?student_id=9", 8, true, http.StatusOK)
	defaults := points.GetMovementsParams{StudentID: 8, Kind: "all", Page: 1, Size: 50}
	want := map[string]any{"items": []any{}, "total": float64(0), "page": float64(1), "page_size": float64(50)}
	if store.params != defaults || !reflect.DeepEqual(result, want) {
		t.Fatalf("params %+v, response %+v", store.params, result)
	}

	day := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	orderID := int64(11)
	store.items = []points.Movement{{
		ID: 42, Type: points.OrderPurchase, Amount: -10, Order: &orderID,
		Created: day, Description: "Покупка",
	}}
	path := "/student/movements?from=2026-12-15&to=2026-12-15&kind=orders&page=1&page_size=100"

	result = request(t, store, path, 8, true, http.StatusOK)
	filter := points.GetMovementsParams{StudentID: 8, Kind: "purchase", Page: 1, Size: 100, From: day, To: day}
	want = map[string]any{
		"items": []any{map[string]any{
			"operation_id": "42", "type": "order_purchase", "amount": "-10", "created_at": "2026-12-15T00:00:00Z",
			"attendance_id": nil, "order_id": "11", "original_operation_id": nil,
			"compensation_operation_id": nil, "description": "Покупка", "compensation_reason": nil,
		}},
		"total": float64(1), "page": float64(1), "page_size": float64(100),
	}
	if store.params != filter || !reflect.DeepEqual(result, want) {
		t.Fatalf("params %+v, response %+v", store.params, result)
	}
}

func TestBP22_GetMovementsInvalidQuery(t *testing.T) {
	t.Parallel()

	for _, query := range []string{
		"page=x", "page=0", "page=10000001", "page_size=0", "page_size=101", "kind=transfer",
		"from=2026-02-29", "to=2026-10-32", "from=2026-12-16&to=2026-12-15",
	} {
		t.Run(query, func(t *testing.T) {
			t.Parallel()

			store := &readStore{}
			result := request(t, store, "/student/movements?"+query, 8, true, http.StatusUnprocessableEntity)
			problem, ok := result["error"].(map[string]any)
			if !ok || problem["code"] != "validation_error" || store.params.StudentID != 0 {
				t.Fatalf("params %+v, response %+v", store.params, result)
			}
		})
	}
}

func TestGetBalanceErrors(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{points.ErrMissing, http.StatusNotFound, "not_found"},
		{points.ErrBusy, http.StatusServiceUnavailable, "busy_retry"},
		{points.ErrTimeout, http.StatusServiceUnavailable, "db_timeout"},
		{context.DeadlineExceeded, http.StatusServiceUnavailable, "db_timeout"},
		{errors.New("unexpected query failure"), http.StatusInternalServerError, "internal"},
	} {
		t.Run(tt.err.Error(), func(t *testing.T) {
			t.Parallel()

			result := request(t, &readStore{err: tt.err}, "/student/balance", 8, true, tt.status)
			problem, ok := result["error"].(map[string]any)
			if !ok || problem["code"] != tt.code {
				t.Fatalf("expected %s, response %+v", tt.code, result)
			}
		})
	}
}
