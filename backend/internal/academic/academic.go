// Package academic связывает расписание, ведомости и импорт.
package academic

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/go-chi/chi/v5"
	a "github.com/goldendime/it_project/backend/internal/academic/model"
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
	http     *httptransport.Handler
	importer service.Importer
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

	repo := postgres.New(pool)
	s := &service.Service{
		Repo:     repo,
		Now:      time.Now,
		Location: loc,
		Spring:   setting("BS_SPRING_START", "02-01"),
		Autumn:   setting("BS_AUTUMN_START", "09-01"),
	}
	horizon, _ := strconv.Atoi(setting("BS_IMPORT_HORIZON_DAYS", "14"))

	var faculties []string
	for _, f := range strings.Split(os.Getenv("BS_IMPORT_FACULTIES"), ",") {
		if f = strings.TrimSpace(f); f != "" {
			faculties = append(faculties, f)
		}
	}

	imp := service.Importer{
		Store:    repo,
		Source:   source.Source{URL: os.Getenv("BS_MAI_SCHEDULE_URL"), Faculties: faculties},
		Now:      time.Now,
		Location: loc,
		Horizon:  horizon,
	}
	return &Service{http: httptransport.New(s, loc), importer: imp}
}

func (s *Service) Register(r chi.Router) { s.http.Register(r) }

func (s *Service) Import(ctx context.Context, file string) (ImportResult, error) {
	return s.importer.Run(ctx, file)
}
