package postgres

import (
	"context"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/jackc/pgx/v5"
)

func (r *Repository) WorkerLease(ctx context.Context, run func(context.Context) error) error {
	conn, err := r.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	session := conn.Hijack()
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = session.Close(closeCtx)
	}()
	var ok bool
	const query = `
		SELECT
		    pg_try_advisory_lock(hashtext('mai.worker'))
	`
	if err = session.QueryRow(ctx, query).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return a.ErrBusy
	}
	workerCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(workerCtx) }()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			cancel()
			<-done
			return ctx.Err()
		case <-tick.C:
			if err = session.Ping(ctx); err != nil {
				cancel()
				<-done
				return err
			}
		}
	}
}
func (r *Repository) DropExpiredSessions(ctx context.Context) error {
	const query = `
		DELETE FROM sessions
		WHERE expires_at <= clock_timestamp()
	`
	_, err := r.Pool.Exec(ctx, query)
	return err
}
// RefreshReports recomputes the materialized monthly attendance summary.
func (r *Repository) RefreshReports(ctx context.Context) error {
	const query = `
		SELECT
		    refresh_attendance_by_group_month()
	`
	_, err := r.Pool.Exec(ctx, query)
	return err
}
func (r *Repository) NextStudents(ctx context.Context, after int64, limit int) ([]int64, error) {
	const query = `
		SELECT student_id
		FROM balances
		WHERE student_id > $1
		ORDER BY student_id
		LIMIT $2
	`
	rows, err := r.Pool.Query(ctx, query, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
func (r *Repository) CheckBalance(ctx context.Context, id int64) (bool, error) {
	var mismatch bool
	err := pgx.BeginTxFunc(ctx, r.Pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		const lock = `
			SELECT value
			FROM balances
			WHERE student_id = $1
			FOR UPDATE
		`
		var balance, total int64
		if err := tx.QueryRow(ctx, lock, id).Scan(&balance); err != nil {
			return err
		}
		const sum = `
			SELECT
			    coalesce(sum(amount), 0)::bigint
			FROM ledger
			WHERE student_id = $1
		`
		if err := tx.QueryRow(ctx, sum, id).Scan(&total); err != nil {
			return err
		}
		mismatch = balance != total
		if mismatch {
			const reason = `
				SELECT
				    set_config('app.reason', 'reconcile', TRUE)
			`
			if _, err := tx.Exec(ctx, reason); err != nil {
				return err
			}
			const repair = `
				UPDATE balances
				SET
				    value = $2,
				    updated_at = clock_timestamp(),
				    checked_at = clock_timestamp()
				WHERE student_id = $1
			`
			_, err := tx.Exec(ctx, repair, id, total)
			return err
		}
		const checked = `
			UPDATE balances
			SET
			    checked_at = clock_timestamp()
			WHERE student_id = $1
		`
		_, err := tx.Exec(ctx, checked, id)
		return err
	})
	return mismatch, err
}
