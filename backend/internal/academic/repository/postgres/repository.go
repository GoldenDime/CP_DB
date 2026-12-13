package postgres

import (
	"context"
	"errors"
	"strconv"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	points "github.com/goldendime/it_project/backend/internal/points/transport"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ Pool *pgxpool.Pool }
type txn struct{ tx pgx.Tx }
type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func list[T any](ctx context.Context, q queryer, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[T])
}
func classify(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return a.ErrMissing
	}
	var db *pgconn.PgError
	if errors.As(err, &db) {
		switch db.Code {
		case "40P01", "40001":
			return a.Problem{Status: 503, Code: "busy_retry"}
		case "55P03", "57014":
			return a.Problem{Status: 503, Code: "db_timeout"}
		}
	}
	return err
}
func (r *Repository) Transaction(ctx context.Context, actor int64, reason string, readOnly bool, fn func(service.Tx) error) error {
	opts := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	if readOnly {
		opts = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	}
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		err = pgx.BeginTxFunc(ctx, r.Pool, opts, func(tx pgx.Tx) error {
			if actor != 0 {
				const query = `
					SELECT
					    set_config('app.user_id', $1, TRUE),
					    set_config('app.reason', $2, TRUE)
				`
				if _, err := tx.Exec(ctx, query, strconv.FormatInt(actor, 10), reason); err != nil {
					return err
				}
			}
			return fn(txn{tx})
		})
		var db *pgconn.PgError
		if !errors.As(err, &db) || db.Code != "40P01" && db.Code != "40001" {
			break
		}
	}
	return classify(err)
}
func (r txn) LockKey(ctx context.Context, actor int64, key string) error {
	return points.LockKey(ctx, r.tx, actor, key)
}
func (r txn) FindOperation(ctx context.Context, actor int64, key string) (*points.Operation, error) {
	return points.Find(ctx, r.tx, actor, key)
}
func (r txn) Post(ctx context.Context, op points.Operation) (int64, error) {
	return points.Post(ctx, r.tx, op)
}
func (r txn) LockRoster(ctx context.Context) error {
	const query = `
		SELECT
		    pg_advisory_xact_lock_shared(hashtext('attendance_roster'))
	`
	_, err := r.tx.Exec(ctx, query)
	return err
}
func (r txn) LockBalances(ctx context.Context, ids []int64) error {
	const query = `
		SELECT student_id
		FROM balances
		WHERE student_id = ANY ($1::bigint[])
		ORDER BY student_id
		FOR UPDATE
	`
	tag, err := r.tx.Exec(ctx, query, ids)
	if err == nil && tag.RowsAffected() != int64(len(ids)) {
		return a.Problem{Status: 422, Code: "student_required"}
	}
	return err
}
func (r txn) LessonState(ctx context.Context, id int64, lock bool) (a.SheetState, error) {
	var st a.SheetState
	const query = `
		SELECT
		    l.attendance_version,
		    l.attendance_submitted_at,
		    t.user_id,
		(l.lesson_date + ts.starts_at) AT TIME ZONE 'Europe/Moscow',
		(l.lesson_date + 1)::timestamp AT TIME ZONE 'Europe/Moscow'
		FROM lessons l
		    JOIN time_slots ts USING (slot_no)
		    JOIN teachers t ON t.id = l.teacher_id
		WHERE l.id = $1
	`
	sql := query
	if lock {
		sql += " FOR UPDATE OF l"
	}
	err := r.tx.QueryRow(ctx, sql, id).Scan(&st.Version, &st.Submitted, &st.Teacher, &st.Start, &st.End)
	return st, err
}
func (r txn) CorrectionAllowed(ctx context.Context, id int64, m a.Mark, reason string) (bool, error) {
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM lesson_groups
		        WHERE lesson_id = $1
		            AND group_id = $2)
		    AND EXISTS (
		        SELECT
		        FROM students
		        WHERE id = $3)
		    AND NOT EXISTS (
		        SELECT
		        FROM users
		        WHERE strpos(lower($4), lower(full_name)) > 0)
		    AND NOT EXISTS (
		        SELECT
		        FROM teachers
		        WHERE strpos(lower($4), lower(full_name)) > 0)
	`
	var ok bool
	err := r.tx.QueryRow(ctx, query, id, m.GroupID, m.StudentID, reason).Scan(&ok)
	return ok, err
}
func (r txn) Rate(ctx context.Context) (int64, error) {
	const query = `
		SELECT
		    value::bigint
		FROM parameters
		WHERE code = 'points_per_lesson'
	`
	var rate int64
	err := r.tx.QueryRow(ctx, query).Scan(&rate)
	return rate, err
}
func (r txn) Mark(ctx context.Context, lesson, student int64) (id int64, status string, group int, err error) {
	const query = `
		SELECT
		    id,
		    status::text,
		    group_id
		FROM attendances
		WHERE lesson_id = $1
		    AND student_id = $2
	`
	err = r.tx.QueryRow(ctx, query, lesson, student).Scan(&id, &status, &group)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return
}
func (r txn) SaveMark(ctx context.Context, lesson int64, m a.Mark, id int64) (int64, error) {
	if id == 0 {
		const query = `
			INSERT INTO attendances(lesson_id, student_id, group_id, status)
			    VALUES ($1, $2, $3, $4)
			RETURNING id
		`
		err := r.tx.QueryRow(ctx, query, lesson, m.StudentID, m.GroupID, m.Status).Scan(&id)
		return id, err
	}
	const query = `
		UPDATE attendances
		SET
		    status = $2,
		    marked_at = clock_timestamp()
		WHERE id = $1
	`
	_, err := r.tx.Exec(ctx, query, id, m.Status)
	return id, err
}
func (r txn) ActiveAward(ctx context.Context, id int64) (int64, int64, error) {
	const query = `
		SELECT
		    o.id,
		(
		        SELECT
		            sum(amount)::bigint
		        FROM ledger
		        WHERE operation_id = o.id)
		FROM operations o
		WHERE o.attendance_id = $1
		    AND o.type = 'attendance_award'
		    AND NOT EXISTS (
		        SELECT
		        FROM operations c
		        WHERE c.original_operation_id = o.id)
	`
	var original, amount int64
	err := r.tx.QueryRow(ctx, query, id).Scan(&original, &amount)
	return original, amount, err
}
func (r txn) FinishSheet(ctx context.Context, id int64, now time.Time) (int64, *time.Time, error) {
	const query = `
		UPDATE lessons
		SET
		    attendance_version = attendance_version + 1,
		    attendance_submitted_at = coalesce(attendance_submitted_at, $2)
		WHERE id = $1
		RETURNING attendance_version,
		    attendance_submitted_at
	`
	var version int64
	var submitted *time.Time
	err := r.tx.QueryRow(ctx, query, id, now).Scan(&version, &submitted)
	return version, submitted, err
}
