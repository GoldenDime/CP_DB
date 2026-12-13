// Package accounts wires the account and administration modules.
package accounts

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	adminstore "github.com/goldendime/it_project/backend/internal/accounts/admin/repository"
	adminservice "github.com/goldendime/it_project/backend/internal/accounts/admin/service"
	adminhttp "github.com/goldendime/it_project/backend/internal/accounts/admin/transport"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	"github.com/goldendime/it_project/backend/internal/accounts/repository"
	"github.com/goldendime/it_project/backend/internal/accounts/service"
	"github.com/goldendime/it_project/backend/internal/accounts/transport"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config = a.Config
type Service struct {
	http  *transport.Handler
	admin adminhttp.Handler
}

func New(pool *pgxpool.Pool, cfg Config) *Service {
	s := service.New(repository.Repository{Pool: pool}, repository.SMTP{Config: cfg}, cfg)
	return &Service{http: transport.New(s, cfg.TrustedProxyCIDR), admin: adminhttp.Handler{Svc: adminservice.New(adminstore.Repository{Pool: pool}, s)}}
}
func (s *Service) Register(r chi.Router)                     { s.http.Register(r); s.admin.Register(r) }
func (s *Service) Middleware(next http.Handler) http.Handler { return s.http.Middleware(next) }
func HashPassword(p string) (string, error)                  { return service.HashPassword(p) }
