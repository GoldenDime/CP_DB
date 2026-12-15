package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/academic"
	"github.com/goldendime/it_project/backend/internal/admin"
	pointsHTTP "github.com/goldendime/it_project/backend/internal/points/transport/http"
	"github.com/goldendime/it_project/backend/internal/shop/repository/photos"
	"github.com/goldendime/it_project/backend/internal/shop/repository/postgres"
	shop "github.com/goldendime/it_project/backend/internal/shop/service"
	shopHTTP "github.com/goldendime/it_project/backend/internal/shop/transport/http"
	"github.com/goldendime/it_project/backend/internal/users"
	"github.com/goldendime/it_project/backend/pkg/web"
)

// routes собирает все модули в одном месте. До маршрутов предметной области
// запрос проходит проверку источника, сессии и роли пользователя.
func routes(pool *pgxpool.Pool, c Config) (http.Handler, error) {
	objects, err := photos.New(c.Photos)
	if err != nil {
		return nil, err
	}

	identity := users.New(pool, c.Users)
	points := pointsService(pool)
	r := chi.NewRouter()
	r.Use(web.Boundary, accessLog, middleware.Recoverer, middleware.Timeout(10*time.Second))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		web.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("BS_MAINTENANCE") == "true" {
			web.Fail(w, 503, "maintenance")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()

		if err := pool.Ping(ctx); err != nil {
			web.Fail(w, 503, "db_unavailable")
			return
		}

		web.JSON(w, 200, map[string]string{"status": "ready"})
	})
	r.Route("/api/v1", func(api chi.Router) {
		api.Use(checkOrigin(c.Origin), identity.Middleware)
		identity.Register(api)
		admin.New(pool, identity).Register(api)
		academic.New(pool).Register(api)
		pointsHTTP.New(points).Register(api)
		shopHTTP.New(shop.New(postgres.New(pool), points, objects, time.Now)).Register(api)
	})
	return r, nil
}

func checkOrigin(allowed string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if origin := r.Header.Get("Origin"); origin != "" && origin != allowed {
				web.Fail(w, http.StatusForbidden, "origin_forbidden")
				return
			}

			if os.Getenv("BS_MAINTENANCE") == "true" {
				web.Fail(w, http.StatusServiceUnavailable, "maintenance")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func serve(ctx context.Context, pool *pgxpool.Pool, c Config) error {
	handler, err := routes(pool, c)
	if err != nil {
		return err
	}

	srv := http.Server{
		Addr: c.Address, Handler: handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Ожидаем завершения активных HTTP-запросов до закрытия пула БД.
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	slog.Info("API listening", "address", c.Address)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			return errors.Join(err, srv.Close())
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		report := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(report, r)
		route := chi.RouteContext(r.Context()).RoutePattern()
		slog.Info("http_request",
			"request_id", w.Header().Get("X-Request-ID"),
			"method", r.Method,
			"route", route,
			"status", report.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}
