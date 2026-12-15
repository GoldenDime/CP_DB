package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
)

func (r txn) LockRoster(ctx context.Context) error {
	const query = `
		SELECT pg_advisory_xact_lock_shared(hashtext('attendance_roster'))
	`
	_, err := r.tx.Exec(ctx, query)
	return err
}

func (r txn) LessonState(ctx context.Context, id int64) (a.SheetState, error) {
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
	if r.write {
		sql += " FOR UPDATE OF l"
	}

	err := r.tx.QueryRow(ctx, sql, id).Scan(&st.Version, &st.Submitted, &st.Teacher, &st.Start, &st.End)
	return st, err
}

// Проверяем историческую группу и исключаем из причины аудита известные ФИО.
func (r txn) CorrectionAllowed(ctx context.Context, id int64, m a.Mark, reason string) (bool, error) {
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM lesson_groups
		        WHERE lesson_id = $1
		            AND group_id = $2
		    )
		    AND EXISTS (
		        SELECT
		        FROM students
		        WHERE id = $3
		    )
		    AND NOT EXISTS (
		        SELECT
		        FROM users
		        WHERE strpos(lower($4), lower(full_name)) > 0
		    )
		    AND NOT EXISTS (
		        SELECT
		        FROM teachers
		        WHERE strpos(lower($4), lower(full_name)) > 0
		    )
	`
	var ok bool
	err := r.tx.QueryRow(ctx, query, id, m.GroupID, m.StudentID, reason).Scan(&ok)

	return ok, err
}

func (r txn) Rate(ctx context.Context) (int64, error) {
	const query = `
		SELECT value::bigint
		FROM parameters
		WHERE code = 'points_per_lesson'
	`
	var rate int64
	err := r.tx.QueryRow(ctx, query).Scan(&rate)

	return rate, err
}

func (r txn) Mark(ctx context.Context, lesson, student int64) (a.SavedMark, error) {
	const query = `
		SELECT
		    id,
		    status::text,
		    group_id
		FROM attendances
		WHERE lesson_id = $1
		    AND student_id = $2
	`
	var mark a.SavedMark
	err := r.tx.QueryRow(ctx, query, lesson, student).Scan(&mark.ID, &mark.Status, &mark.GroupID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}

	return mark, err
}

// SaveMark меняет только статус и время. Связь со студентом, занятием
// и исторической группой устанавливается один раз при вставке.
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
		RETURNING id
	`
	err := r.tx.QueryRow(ctx, query, id, m.Status).Scan(&id)

	return id, err
}

func (r txn) ActiveAward(ctx context.Context, id int64) (int64, int64, error) {
	const query = `
		SELECT
		    o.id,
		    (
		        SELECT SUM(amount)::bigint
		        FROM ledger
		        WHERE operation_id = o.id
		    )
		FROM operations o
		WHERE o.attendance_id = $1
		    AND o.type = 'attendance_award'
		    AND NOT EXISTS (
		        SELECT
		        FROM operations c
		        WHERE c.original_operation_id = o.id
		    )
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
		    attendance_submitted_at = COALESCE(attendance_submitted_at, $2)
		WHERE id = $1
		RETURNING attendance_version,
		    attendance_submitted_at
	`
	var version int64

	var submitted *time.Time
	err := r.tx.QueryRow(ctx, query, id, now).Scan(&version, &submitted)
	return version, submitted, err
}
