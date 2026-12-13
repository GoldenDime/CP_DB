package transport

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	"github.com/goldendime/it_project/backend/internal/accounts/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Handler struct {
	svc     *service.Service
	trusted *net.IPNet
}

func New(s *service.Service, proxy string) *Handler {
	_, n, _ := net.ParseCIDR(proxy)
	return &Handler{svc: s, trusted: n}
}

type Action func(*http.Request) (any, error)

func Handle(status int, action Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		v, err := action(r)
		if err != nil {
			WriteError(w, err)
			return
		}
		if status == 204 {
			w.WriteHeader(status)
			return
		}
		web.JSON(w, status, v)
	}
}
func WriteError(w http.ResponseWriter, err error) {
	var f *a.Error
	if errors.As(err, &f) {
		if f.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(f.RetryAfter))
		}
		if f.Field != "" {
			web.JSON(w, f.Status, map[string]any{"error": map[string]any{"code": f.Code, "message": "Проверьте значения полей", "details": nil, "fields": map[string]string{f.Field: "Проверьте значение"}, "request_id": w.Header().Get("X-Request-ID")}})
			return
		}
		web.Failure(w, f.Status, f.Code, f.Details)
		return
	}
	if errors.Is(err, a.ErrMissing) {
		web.Fail(w, 404, "not_found")
		return
	}
	slog.Error("account action failed")
	web.Fail(w, 500, "internal")
}
func Body[T any](r *http.Request) (T, error) {
	var v T
	if err := web.Decode(r, &v); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return v, a.Fail(413, "payload_too_large")
		}
		return v, a.Fail(400, "bad_request")
	}
	return v, nil
}

type sessionKey struct{}

func Session(r *http.Request) a.SessionState {
	v, _ := r.Context().Value(sessionKey{}).(a.SessionState)
	return v
}
func token(r *http.Request) string {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return parts[1]
}
func public(method, path string) bool {
	if method == http.MethodGet {
		name, photo := strings.CutPrefix(path, "/files/products/")
		return path == "/consent" || photo && name != "" && name != "." && name != ".." && !strings.Contains(name, "/")
	}
	if method == http.MethodPost {
		switch path {
		case "/auth/register/code", "/auth/register", "/auth/password-reset/code", "/auth/password-reset", "/auth/login":
			return true
		}
	}
	return false
}
func (s *Handler) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1")
		if public(r.Method, path) {
			next.ServeHTTP(w, r)
			return
		}
		state, err := s.svc.Authenticate(r.Context(), token(r))
		if err != nil {
			WriteError(w, err)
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
func method[I, O any](fn func(context.Context, I) (O, error)) Action {
	return func(r *http.Request) (any, error) {
		v, err := Body[I](r)
		if err != nil {
			return nil, err
		}
		return fn(r.Context(), v)
	}
}
func (s *Handler) Register(r chi.Router) {
	r.Get("/consent", Handle(200, func(*http.Request) (any, error) { return s.svc.Consent(), nil }))
	for _, p := range []struct{ path, purpose string }{{"/auth/register/code", "registration"}, {"/auth/password-reset/code", "password_reset"}} {
		r.Post(p.path, Handle(200, method(func(ctx context.Context, in a.CodeRequest) (a.Sent, error) {
			return s.svc.RequestCode(ctx, p.purpose, in)
		})))
	}
	r.Post("/auth/register", Handle(201, method(s.svc.Register)))
	r.Post("/auth/login", Handle(200, func(r *http.Request) (any, error) {
		in, err := Body[a.Credentials](r)
		if err != nil {
			return nil, err
		}
		return s.svc.Login(r.Context(), in, s.remoteKey(r))
	}))
	r.Post("/auth/password-reset", Handle(204, method(func(ctx context.Context, in a.Reset) (any, error) { return nil, s.svc.Reset(ctx, in) })))
	r.Get("/auth/onboarding", Handle(200, func(r *http.Request) (any, error) {
		c := s.svc.Consent()
		return map[string]any{"consent_version": c.Version, "consent_text": c.Text, "must_change_password": Session(r).Pending}, nil
	}))
	r.Post("/auth/onboarding", Handle(200, func(r *http.Request) (any, error) {
		in, err := Body[a.Onboarding](r)
		if err != nil {
			return nil, err
		}
		return s.svc.Onboard(r.Context(), web.UserID(r), token(r), in)
	}))
	r.Post("/auth/logout", Handle(204, func(r *http.Request) (any, error) { return nil, s.svc.Logout(r.Context(), token(r)) }))
	r.Get("/me", Handle(200, func(r *http.Request) (any, error) { return Session(r).Profile, nil }))
	r.Get("/faculties", Handle(200, func(r *http.Request) (any, error) {
		v, err := s.svc.Faculties(r.Context())
		return map[string]any{"items": v}, err
	}))
	r.Get("/groups", Handle(200, func(r *http.Request) (any, error) {
		f, err := OptionalInt(r, "faculty_id")
		if err != nil {
			return nil, err
		}
		c, err := OptionalInt(r, "course")
		if err != nil {
			return nil, err
		}
		v, err := s.svc.Groups(r.Context(), f, c)
		return map[string]any{"items": v}, err
	}))
	r.Post("/me/student", Handle(201, func(r *http.Request) (any, error) {
		in, err := Body[struct {
			Group int `json:"group_id,string"`
		}](r)
		if err != nil {
			return nil, err
		}
		return s.svc.Enroll(r.Context(), Session(r).Profile, in.Group)
	}))
}
func OptionalInt(r *http.Request, param string) (int, error) {
	s := r.URL.Query().Get(param)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, a.Invalid(param)
	}
	return n, nil
}
