package service

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

type JobsStore interface {
	WorkerLease(context.Context, func(context.Context) error) error
	DropExpiredSessions(context.Context) error
	RefreshReports(context.Context) error
	NextStudents(context.Context, int64, int) ([]int64, error)
	CheckBalance(context.Context, int64) (bool, error)
}
type Jobs struct {
	Store          JobsStore
	Importer       Importer
	File           string
	ImportAt       string
	ReconcileEvery time.Duration
	HeartbeatFile  string
}

func (j Jobs) Reconcile(ctx context.Context) (int, error) {
	var after int64
	fixed := 0
	for {
		ids, err := j.Store.NextStudents(ctx, after, 256)
		if err != nil {
			return fixed, err
		}
		if len(ids) == 0 {
			return fixed, nil
		}
		for _, id := range ids {
			mismatch, err := j.Store.CheckBalance(ctx, id)
			if err != nil {
				return fixed, err
			}
			if mismatch {
				fixed++
				slog.Info("balance_mismatch", "student_id", id)
			}
		}
		after = ids[len(ids)-1]
	}
}

func (j Jobs) Run(ctx context.Context) error {
	at, err := time.Parse("15:04", j.ImportAt)
	if err != nil || j.ReconcileEvery <= 0 {
		return fmt.Errorf("invalid worker schedule")
	}
	return j.Store.WorkerLease(ctx, func(ctx context.Context) error {
		ctx, cancel := context.WithCancel(ctx)
		var workers sync.WaitGroup
		defer func() { cancel(); workers.Wait() }()
		heartbeat := time.NewTicker(time.Minute)
		defer heartbeat.Stop()
		if j.HeartbeatFile != "" {
			if err := os.WriteFile(j.HeartbeatFile, nil, 0600); err != nil {
				return fmt.Errorf("create worker heartbeat: %w", err)
			}
			defer func() { _ = os.Remove(j.HeartbeatFile) }()
		}
		busy := map[string]bool{}
		done := make(chan string, 3)
		nextImport := func() time.Duration {
			now := j.Importer.Now().In(j.Importer.Location)
			next := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, j.Importer.Location)
			if !next.After(now) {
				next = next.AddDate(0, 0, 1)
			}
			return next.Sub(now)
		}
		start := func(name string, fn func(context.Context) error) {
			if busy[name] {
				slog.Warn("job_still_running", "job", name)
				return
			}
			busy[name] = true
			workers.Add(1)
			go func() {
				defer workers.Done()
				if err := fn(ctx); err != nil && ctx.Err() == nil {
					slog.Error("job_failed", "job", name, "error", err)
				}
				select {
				case done <- name:
				case <-ctx.Done():
				}
			}()
		}
		runImport := func(ctx context.Context) error { _, err := j.Importer.Run(ctx, j.File); return err }
		// The hourly check also refreshes the materialized report data.
		runCheck := func(ctx context.Context) error {
			if _, err := j.Reconcile(ctx); err != nil {
				return err
			}
			return j.Store.RefreshReports(ctx)
		}
		start("import", runImport)
		im := time.NewTimer(nextImport())
		defer im.Stop()
		ck := time.NewTimer(time.Minute)
		defer ck.Stop()
		cleanup := time.NewTicker(24 * time.Hour)
		defer cleanup.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case now := <-heartbeat.C:
				if j.HeartbeatFile != "" {
					if err := os.Chtimes(j.HeartbeatFile, now, now); err != nil {
						return fmt.Errorf("update worker heartbeat: %w", err)
					}
				}
			case name := <-done:
				delete(busy, name)
			case <-im.C:
				start("import", runImport)
				im.Reset(nextImport())
			case <-ck.C:
				start("reconcile", runCheck)
				ck.Reset(j.ReconcileEvery)
			case <-cleanup.C:
				start("session_cleanup", j.Store.DropExpiredSessions)
			}
		}
	})
}
