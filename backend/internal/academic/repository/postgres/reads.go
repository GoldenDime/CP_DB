package postgres

import (
	"context"
	"errors"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/jackc/pgx/v5"
)

// Roster объединяет текущий состав с ранее отмеченными студентами.
// При переводе показываем группу из отметки, при уходе из состава запрещаем правки.
func (r txn) Roster(ctx context.Context, id int64, teacher *int64) ([]a.RosterRow, error) {
	const query = `
		WITH candidates AS (
		    SELECT st.id, st.group_id
		    FROM lesson_groups lg
		    JOIN students st ON st.group_id = lg.group_id
		    WHERE lg.lesson_id = $1
		    UNION
		    SELECT a.student_id, (SELECT group_id FROM students WHERE id = a.student_id)
		    FROM attendances a
		    WHERE a.lesson_id = $1
		)
		SELECT c.id,
		       coalesce(a.group_id, c.group_id),
		       (SELECT number FROM groups WHERE id = coalesce(a.group_id, c.group_id)) AS group_number,
		       u.full_name,
		       a.status::text,
		       a.id IS NULL AND l.attendance_submitted_at IS NOT NULL AS is_new,
		       lg.group_id IS NULL
		FROM candidates c
		JOIN lessons l ON l.id = $1
		JOIN LATERAL (
		    SELECT full_name
		    FROM users
		    WHERE id = c.id AND is_active
		    LIMIT 1
		) u ON true
		LEFT JOIN attendances a ON a.lesson_id = $1 AND a.student_id = c.id
		LEFT JOIN lesson_groups lg ON lg.lesson_id = $1 AND lg.group_id = c.group_id
		WHERE c.id IS DISTINCT FROM $2::bigint
		ORDER BY group_number, is_new, u.full_name, c.id
	`
	return list[a.RosterRow](ctx, r.tx, query, id, teacher)
}

func (r *Repository) Lessons(ctx context.Context, actor int64, date, now time.Time) ([]a.Lesson, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var teacher int
	const get = `
		SELECT id
		FROM teachers
		WHERE user_id = $1
	`
	err := r.pool.QueryRow(ctx, get, actor).Scan(&teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.ErrUnlinked
	}

	if err != nil {
		return nil, classify(err)
	}

	const query = `
		SELECT
		    l.id,
		    l.lesson_date::text,
		    l.slot_no,
		    to_char(t.starts_at, 'HH24:MI'),
		    to_char(t.ends_at, 'HH24:MI'),
		    s.name,
		    l.kind::text,
		    l.room,
		    ARRAY (
		        SELECT g.number
		        FROM lesson_groups lg
		        JOIN groups g ON g.id = lg.group_id
		        WHERE lg.lesson_id = l.id
		        ORDER BY g.number
		    ),
		    l.attendance_submitted_at,
		    l.attendance_version,
		    ($3::timestamptz AT TIME ZONE 'Europe/Moscow')::date = l.lesson_date
		        AND ($3::timestamptz AT TIME ZONE 'Europe/Moscow')::time >= t.starts_at
		FROM lessons l
		JOIN time_slots t USING (slot_no)
		JOIN subjects s ON s.id = l.subject_id
		WHERE l.teacher_id = $1
		    AND l.lesson_date = $2::date
		ORDER BY l.slot_no, l.id
	`
	items, err := list[a.Lesson](ctx, r.pool, query, teacher, date.Format(time.DateOnly), now)
	return items, classify(err)
}

func (r *Repository) StudentAttendance(ctx context.Context, id int64, from, to time.Time) ([]a.StudentMark, error) {
	const query = `
		SELECT
		    a.id,
		    l.lesson_date::text,
		    l.slot_no,
		    s.name,
		    l.kind::text,
		    a.status::text,
		    coalesce((
		        SELECT SUM(le.amount)::bigint
		        FROM operations o
		        JOIN ledger le ON le.operation_id = o.id
		        WHERE o.attendance_id = a.id
		    ), 0)
		FROM attendances a
		    JOIN lessons l ON l.id = a.lesson_id
		    JOIN subjects s ON s.id = l.subject_id
		WHERE a.student_id = $1
		    AND l.lesson_date BETWEEN $2::date AND $3::date
		ORDER BY l.lesson_date DESC,
		    l.slot_no DESC,
		    l.id DESC
	`
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	items, err := list[a.StudentMark](ctx, r.pool, query, id, from.Format(time.DateOnly), to.Format(time.DateOnly))
	return items, classify(err)
}
