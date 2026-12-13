// Package academic wires schedule, attendance, points reads and background jobs.
package academic

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/go-chi/chi/v5"
	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/goldendime/it_project/backend/internal/academic/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/academic/repository/source"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	httptransport "github.com/goldendime/it_project/backend/internal/academic/transport/http"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrBusy = a.ErrBusy
var ErrDatabase = a.ErrDatabase

type ImportResult = a.ImportResult
type Service struct {
	http httptransport.Handler
	jobs service.Jobs
}

func setting(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func New(pool *pgxpool.Pool) *Service {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		panic(err)
	}
	repo := &postgres.Repository{Pool: pool}
	s := &service.Service{Repo: repo, Now: time.Now, Location: loc, Spring: setting("BS_SPRING_START", "02-01"), Autumn: setting("BS_AUTUMN_START", "09-01")}
	horizon, _ := strconv.Atoi(setting("BS_IMPORT_HORIZON_DAYS", "14"))
	var faculties []string
	for _, f := range strings.Split(os.Getenv("BS_IMPORT_FACULTIES"), ",") {
		if f = strings.TrimSpace(f); f != "" {
			faculties = append(faculties, f)
		}
	}
	imp := service.Importer{Store: repo, Source: source.Source{URL: os.Getenv("BS_MAI_SCHEDULE_URL"), Faculties: faculties}, Now: time.Now, Location: loc, Horizon: horizon}
	period, _ := time.ParseDuration(setting("BS_RECONCILE_EVERY", "1h"))
	return &Service{http: httptransport.Handler{Service: s}, jobs: service.Jobs{Store: repo, Importer: imp, File: os.Getenv("BS_IMPORT_FILE"), ImportAt: setting("BS_IMPORT_AT", "03:00"), ReconcileEvery: period, HeartbeatFile: os.Getenv("BS_WORKER_HEARTBEAT")}}
}
func (s *Service) Register(r chi.Router) { s.http.Register(r) }
func (s *Service) Import(ctx context.Context, file string) (ImportResult, error) {
	return s.jobs.Importer.Run(ctx, file)
}
func (s *Service) Reconcile(ctx context.Context) (int, error) { return s.jobs.Reconcile(ctx) }
func (s *Service) Worker(ctx context.Context) error           { return s.jobs.Run(ctx) }
