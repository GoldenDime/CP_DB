package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Schedule задаёт московское время импорта и период проверки балансов.
type Schedule struct {
	ImportAt       string
	ReconcileEvery time.Duration
	HeartbeatFile  string
}

type Task func(context.Context) error

// Tasks связывает расписание с теми же сценариями, которые доступны из CLI.
type Tasks struct {
	Import              Task
	Reconcile           func(context.Context) (int, error)
	RefreshReports      Task
	DropExpiredSessions Task
}

func (tasks Tasks) reconcileAndRefresh(ctx context.Context) error {
	if _, err := tasks.Reconcile(ctx); err != nil {
		return fmt.Errorf("reconcile balances: %w", err)
	}
	return tasks.RefreshReports(ctx)
}

// До утра следующего дня может быть больше или меньше 24 часов.
func untilImport(now, at time.Time) time.Duration {
	next := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}

	return next.Sub(now)
}

// Run выполняет пропущенный импорт сразу после старта. При потере
// блокировки отменяет активные задачи до освобождения соединения.
func Run(ctx context.Context, pool *pgxpool.Pool, schedule Schedule, tasks Tasks) (err error) {
	at, err := time.Parse("15:04", schedule.ImportAt)
	if err != nil || schedule.ReconcileEvery <= 0 {
		return errors.New("invalid worker schedule")
	}

	location, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return err
	}

	session, err := acquire(ctx, pool)
	if err != nil {
		return err
	}

	defer func() { err = errors.Join(err, closeSession(session)) }()

	if path := schedule.HeartbeatFile; path != "" {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			return fmt.Errorf("create worker heartbeat: %w", err)
		}

		defer func() {
			if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}()
	}

	ctx, cancel := context.WithCancel(ctx)
	jobs := newJobs()
	defer func() { cancel(); jobs.wait.Wait() }()

	nextImport := func() time.Duration { return untilImport(time.Now().In(location), at) }
	importTimer := time.NewTimer(nextImport())
	defer importTimer.Stop()

	checkTimer := time.NewTimer(time.Minute)
	defer checkTimer.Stop()

	cleanup := time.NewTicker(24 * time.Hour)
	defer cleanup.Stop()

	heartbeat := time.NewTicker(time.Minute)
	defer heartbeat.Stop()

	lease := time.NewTicker(5 * time.Second)
	defer lease.Stop()

	jobs.start(ctx, "import", tasks.Import)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-lease.C:
			if err := checkSession(ctx, session); err != nil {
				return err
			}
		case now := <-heartbeat.C:
			if path := schedule.HeartbeatFile; path != "" {
				if err := os.Chtimes(path, now, now); err != nil {
					return fmt.Errorf("update worker heartbeat: %w", err)
				}
			}

		case name := <-jobs.done:
			delete(jobs.running, name)

		case <-importTimer.C:
			jobs.start(ctx, "import", tasks.Import)
			importTimer.Reset(nextImport())

		case <-checkTimer.C:
			jobs.start(ctx, "reconcile", tasks.reconcileAndRefresh)
			checkTimer.Reset(schedule.ReconcileEvery)

		case <-cleanup.C:
			jobs.start(ctx, "session_cleanup", tasks.DropExpiredSessions)
		}
	}
}

// Только цикл планировщика изменяет running. Задачи сообщают о завершении
// через канал, поэтому разные задачи выполняются параллельно без общей блокировки.
type jobs struct {
	running map[string]bool
	done    chan string
	wait    sync.WaitGroup
}

func newJobs() *jobs { return &jobs{running: make(map[string]bool, 3), done: make(chan string, 3)} }

func (j *jobs) start(ctx context.Context, name string, task Task) {
	if j.running[name] {
		slog.Warn("job_still_running", "job", name)
		return
	}

	j.running[name] = true
	j.wait.Go(func() {
		jobCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
		defer cancel()

		if err := task(jobCtx); err != nil && ctx.Err() == nil {
			slog.Error("job_failed", "job", name, "error", err)
		}

		select {
		case j.done <- name:
		case <-ctx.Done():
		}
	})
}
