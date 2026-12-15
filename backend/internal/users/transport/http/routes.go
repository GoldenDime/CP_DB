// Package transport подключает HTTP-маршруты профиля и авторизации.
package transport

import (
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/service"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type Handler struct {
	svc     *service.Service
	trusted *net.IPNet
}

// New учитывает заголовки пересылки только от доверенного прокси.
func New(s *service.Service, proxy string) *Handler {
	_, network, _ := net.ParseCIDR(proxy)
	return &Handler{svc: s, trusted: network}
}

// Register подключает вход, регистрацию и профиль в группе маршрутов /api/v1.
func (s *Handler) Register(r chi.Router) {
	r.Get("/consent", web.Handle(http.StatusOK, s.consent, writeError))

	r.Post("/auth/register/code", web.Handle(http.StatusOK, s.requestCode(users.RegistrationCode), writeError))
	r.Post("/auth/register", web.Handle(http.StatusCreated, s.register, writeError))
	r.Post("/auth/password-reset/code", web.Handle(http.StatusOK, s.requestCode(users.PasswordResetCode), writeError))
	r.Post("/auth/password-reset", web.Handle(http.StatusNoContent, s.resetPassword, writeError))
	r.Post("/auth/login", web.Handle(http.StatusOK, s.login, writeError))
	r.Post("/auth/logout", web.Handle(http.StatusNoContent, s.logout, writeError))
	r.Get("/auth/onboarding", web.Handle(http.StatusOK, s.onboarding, writeError))
	r.Post("/auth/onboarding", web.Handle(http.StatusOK, s.finishOnboarding, writeError))

	r.Get("/me", web.Handle(http.StatusOK, s.profile, writeError))
	r.Get("/faculties", web.Handle(http.StatusOK, s.faculties, writeError))
	r.Get("/groups", web.Handle(http.StatusOK, s.groups, writeError))
	r.Post("/me/student", web.Handle(http.StatusCreated, s.enroll, writeError))
}
