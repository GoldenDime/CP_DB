package transport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type pendingRepo struct{ service.Repository }

func (pendingRepo) Session(context.Context, []byte) (users.SessionState, error) {
	now := time.Now()
	return users.SessionState{
		Active: true, Pending: true, LastSeen: now, Expires: now.Add(time.Hour),
		Profile: users.Profile{ID: 11, Roles: []string{"teacher"}},
	}, nil
}

func TestBP18PendingTeacher(t *testing.T) {
	t.Parallel()

	handler := New(service.New(pendingRepo{}, nil, users.Config{}), "")
	next := handler.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if web.UserID(r) != 11 || !session(r).Pending {
			t.Fatal("missing user in request")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/auth/onboarding", 204},
		{"POST", "/auth/onboarding", 204},
		{"POST", "/auth/logout", 204},
		{"GET", "/me", 403},
		{"GET", "/teacher/lessons", 403},
		{"POST", "/me/student", 403},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1"+tc.path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		next.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s: got %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestBP18RetryAfter(t *testing.T) {
	t.Parallel()

	w := httptest.NewRecorder()
	w.Header().Set("X-Request-ID", "test")
	writeError(w, fmt.Errorf("issue code: %w", users.Retry("code_resend_too_soon", time.Second+time.Millisecond)))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" {
		t.Fatalf("unexpected status/headers: %d %v", w.Code, w.Header())
	}

	var body struct {
		Error struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}

	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "code_resend_too_soon" || body.Error.RequestID != "test" {
		t.Fatalf("unexpected body: %s", w.Body)
	}
}
