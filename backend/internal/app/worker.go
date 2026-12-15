package app

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/academic"
	"github.com/goldendime/it_project/backend/internal/admin"
	pointsDB "github.com/goldendime/it_project/backend/internal/points/repository/postgres"
	points "github.com/goldendime/it_project/backend/internal/points/service"
	"github.com/goldendime/it_project/backend/internal/users"
	"github.com/goldendime/it_project/backend/internal/worker"
)

// HTTP, CLI и воркер используют один способ сборки сервиса баллов.
func pointsService(pool *pgxpool.Pool) *points.Service {
	return points.New(pointsDB.New(pool))
}

func runWorker(ctx context.Context, pool *pgxpool.Pool, c Config) error {
	interval, err := time.ParseDuration(setting("BS_RECONCILE_EVERY", "1h"))
	if err != nil {
		return fmt.Errorf("invalid BS_RECONCILE_EVERY: %w", err)
	}

	schedule := worker.Schedule{
		ImportAt:       setting("BS_IMPORT_AT", "03:00"),
		ReconcileEvery: interval,
		HeartbeatFile:  setting("BS_WORKER_HEARTBEAT", ""),
	}
	lessons := academic.New(pool)
	identity := users.New(pool, c.Users)

	tasks := worker.Tasks{
		Import: func(ctx context.Context) error {
			_, err := lessons.Import(ctx, c.Schedule)
			return err
		},
		Reconcile:           pointsService(pool).ReconcileBalances,
		RefreshReports:      admin.New(pool, identity).RefreshReports,
		DropExpiredSessions: identity.DropExpiredSessions,
	}
	return worker.Run(ctx, pool, schedule, tasks)
}
