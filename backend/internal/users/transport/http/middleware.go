package transport

import (
	"context"
	"net/http"
	"strings"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type sessionKey struct{}

func session(r *http.Request) users.SessionState {
	v, _ := r.Context().Value(sessionKey{}).(users.SessionState)
	return v
}

func token(r *http.Request) string {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}

	return parts[1]
}

var publicActions = map[string]bool{
	"/auth/register/code":       true,
	"/auth/register":            true,
	"/auth/password-reset/code": true,
	"/auth/password-reset":      true,
	"/auth/login":               true,
}

func public(method, path string) bool {
	if method == http.MethodPost {
		return publicActions[path]
	}
	if method != http.MethodGet {
		return false
	}
	if path == "/consent" {
		return true
	}

	// Публично читается только один файл. Вложенные пути и переходы по каталогам закрыты.
	name, photo := strings.CutPrefix(path, "/files/products/")
	return photo && name != "" && name != "." && name != ".." && !strings.Contains(name, "/")
}

// Middleware проверяет сессию на каждом закрытом запросе. До смены
// временного пароля оставляет доступ только к первому входу и выходу.
func (s *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if public(r.Method, path) {
			next.ServeHTTP(w, r)
			return
		}

		state, err := s.svc.Authenticate(r.Context(), token(r))
		if err != nil {
			writeError(w, err)
			return
		}

		if state.Pending && path != "/auth/onboarding" && path != "/auth/logout" {
			web.Fail(w, 403, "onboarding_required")
			return
		}

		r = web.WithUser(r, state.Profile.ID, state.Profile.Roles, state.Profile.StudentID != nil)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, state)))
	})
}
