package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/goldendime/it_project/backend/internal/academic"
	"github.com/goldendime/it_project/backend/internal/accounts"
	"github.com/goldendime/it_project/backend/internal/shop/repository/photos"
	"github.com/goldendime/it_project/backend/internal/shop/repository/postgres"
	shop "github.com/goldendime/it_project/backend/internal/shop/service"
	"github.com/goldendime/it_project/backend/internal/shop/transport"
	"github.com/goldendime/it_project/backend/pkg/web"
	"github.com/jackc/pgx/v5/pgxpool"
)

func serve(ctx context.Context, pool *pgxpool.Pool, c Config) error {
	objects, err := photos.New(c.Photos)
	if err != nil {
		return err
	}
	identity := accounts.New(pool, c.Accounts)
	r := chi.NewRouter()
	r.Use(web.Boundary, accessLog, middleware.Recoverer, middleware.Timeout(10*time.Second))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { web.JSON(w, 200, map[string]string{"status": "ok"}) })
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
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if origin := r.Header.Get("Origin"); origin != "" && origin != c.Origin {
					web.Fail(w, 403, "origin_forbidden")
					return
				}
				if os.Getenv("BS_MAINTENANCE") == "true" {
					web.Fail(w, 503, "maintenance")
					return
				}
				next.ServeHTTP(w, r)
			})
		}, identity.Middleware)
		identity.Register(api)
		academic.New(pool).Register(api)
		transport.New(shop.New(postgres.New(pool), objects, time.Now), objects).Register(api)
	})
	srv := http.Server{Addr: c.Address, Handler: r, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	slog.Info("API listening", "address", c.Address)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func logging(dir, command string) func() {
	var dest io.Writer = os.Stdout
	var files []*dailyFile
	var imports *dailyFile
	if dir != "" {
		if err := os.MkdirAll(dir, 0750); err == nil {
			if command == "serve" || command == "worker" {
				name := "api"
				if command == "worker" {
					name = "worker"
				}
				if f, err := openDaily(filepath.Join(dir, "app-"+name+".log")); err == nil {
					files = append(files, f)
					dest = io.MultiWriter(os.Stdout, f)
				}
			}
			if command == "worker" || command == "import" || command == "init" {
				if f, err := openDaily(filepath.Join(dir, "import.log")); err == nil {
					files = append(files, f)
					imports = f
				}
			}
		}
	}
	var handler slog.Handler = slog.NewJSONHandler(dest, nil)
	if imports != nil {
		handler = slog.NewMultiHandler(handler, importHandler{slog.NewJSONHandler(imports, nil)})
	}
	slog.SetDefault(slog.New(handler).With("proc", command))
	return func() {
		for _, f := range files {
			_ = f.Close()
		}
	}
}

type importHandler struct{ slog.Handler }

func (h importHandler) Handle(ctx context.Context, r slog.Record) error {
	if strings.HasPrefix(r.Message, "import_") {
		return h.Handler.Handle(ctx, r)
	}
	return nil
}

func (h importHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return importHandler{h.Handler.WithAttrs(a)}
}

func (h importHandler) WithGroup(name string) slog.Handler {
	return importHandler{h.Handler.WithGroup(name)}
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		report := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(report, r)
		route := chi.RouteContext(r.Context()).RoutePattern()
		slog.Info("http_request", "request_id", w.Header().Get("X-Request-ID"), "method", r.Method, "route", route, "status", report.Status(), "duration_ms", time.Since(start).Milliseconds())
	})
}
