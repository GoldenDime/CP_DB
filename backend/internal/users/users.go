// Package users подключает вход, регистрацию и профиль пользователя к приложению.
package users

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/users/mail"
	model "github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/users/service"
	transport "github.com/goldendime/it_project/backend/internal/users/transport/http"
)

type Config = model.Config

type Service struct {
	http     *transport.Handler
	users    *service.Service
	sessions postgres.Repository
}

// New создаёт один сервис и общие лимиты для всех запросов к учётным записям.
func New(pool *pgxpool.Pool, cfg Config) *Service {
	repo := postgres.Repository{Pool: pool}
	users := service.New(repo, mail.SMTP{Config: cfg}, cfg)
	return &Service{
		http:     transport.New(users, cfg.TrustedProxyCIDR),
		users:    users,
		sessions: repo,
	}
}

// Register подключает маршруты авторизации, профиля и справочников.
func (s *Service) Register(r chi.Router) { s.http.Register(r) }

// Middleware проверяет сессию перед вызовом закрытого маршрута.
func (s *Service) Middleware(next http.Handler) http.Handler { return s.http.Middleware(next) }

// Temporary выдаёт администратору новый временный пароль и его хеш для записи.
func (s *Service) Temporary(ctx context.Context) (string, string, error) {
	return s.users.Temporary(ctx)
}

// DropExpiredSessions удаляет просроченные сессии по запросу фоновой задачи.
func (s *Service) DropExpiredSessions(ctx context.Context) error {
	return s.sessions.DropExpiredSessions(ctx)
}

// HashPassword подготавливает хеш для начального заполнения базы.
func HashPassword(password string) (string, error) {
	return service.HashPassword(password)
}
