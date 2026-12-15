// Package admin собирает административный API и задачу обновления отчётов.
package admin

import (
	"context"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/admin/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/admin/service"
	adminhttp "github.com/goldendime/it_project/backend/internal/admin/transport/http"
)

type Module struct {
	handler    adminhttp.Handler
	repository postgres.Repository
}

func New(pool *pgxpool.Pool, passwords service.Passwords) *Module {
	repo := postgres.Repository{Pool: pool}
	return &Module{
		handler:    adminhttp.Handler{Service: service.New(repo, passwords)},
		repository: repo,
	}
}

// Register подключает защищённые маршруты. Исправления ведомостей принадлежат academic.
func (m *Module) Register(r chi.Router) {
	m.handler.Register(r)
}

// RefreshReports запускается воркером после успешной сверки без учётной записи пользователя.
// Для ручного запуска через API сервис отдельно проверяет роль администратора.
func (m *Module) RefreshReports(ctx context.Context) error {
	return m.repository.Within(ctx, 0, "", func(ctx context.Context, tx service.Tx) error {
		_, err := tx.RefreshAttendance(ctx)
		return err
	})
}
