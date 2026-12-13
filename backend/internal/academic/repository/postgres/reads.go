package postgres

import (
	"context"
	"errors"
	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/jackc/pgx/v5"
	"time"
)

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
	var teacher int
	const get = `
		SELECT id
		FROM teachers
		WHERE user_id = $1
	`
	err := r.Pool.QueryRow(ctx, get, actor).Scan(&teacher)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.Problem{Status: 403, Code: "schedule_not_linked"}
	}
	if err != nil {
		return nil, err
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
		        ORDER BY g.number),
		        l.attendance_submitted_at,
		        l.attendance_version,
		($3::timestamptz AT TIME ZONE 'Europe/Moscow')::date = l.lesson_date
		        AND ($3::timestamptz AT TIME ZONE 'Europe/Moscow')::time >= t.starts_at
		    FROM lessons l
		        JOIN time_slots t USING (slot_no)
		        JOIN subjects s ON s.id = l.subject_id
		    WHERE l.teacher_id = $1
		        AND l.lesson_date = $2::date
		    ORDER BY l.slot_no,
		        l.id
	`
	return list[a.Lesson](ctx, r.Pool, query, teacher, date.Format(time.DateOnly), now)
}
func (r *Repository) Balance(ctx context.Context, id int64) (a.Balance, error) {
	var b a.Balance
	const query = `
		SELECT
		    value,
		    greatest(0, value),
		    greatest(0, - value),
		    updated_at,
		    checked_at
		FROM balances
		WHERE student_id = $1
	`
	err := r.Pool.QueryRow(ctx, query, id).Scan(&b.Balance, &b.Available, &b.Debt, &b.Updated, &b.Checked)
	return b, classify(err)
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
		        SELECT
		            sum(le.amount)::bigint FROM operations o
		        JOIN ledger le ON le.operation_id = o.id
		        WHERE o.attendance_id = a.id), 0)
		FROM attendances a
		    JOIN lessons l ON l.id = a.lesson_id
		    JOIN subjects s ON s.id = l.subject_id
		WHERE a.student_id = $1
		    AND l.lesson_date BETWEEN $2::date AND $3::date
		ORDER BY l.lesson_date DESC,
		    l.slot_no DESC,
		    l.id DESC
	`
	return list[a.StudentMark](ctx, r.Pool, query, id, from.Format(time.DateOnly), to.Format(time.DateOnly))
}

const historyFilter = `
			FROM operations o
			WHERE o.student_id = $1
			  AND ($2::date IS NULL OR o.created_at >= ($2::date::timestamp AT TIME ZONE 'Europe/Moscow'))
			  AND ($3::date IS NULL OR o.created_at < (($3::date + 1)::timestamp AT TIME ZONE 'Europe/Moscow'))
			  AND (
			      $4::text = 'all'
			      OR ($4 = 'attendance' AND o.attendance_id IS NOT NULL)
			      OR ($4 = 'purchase' AND o.order_id IS NOT NULL)
			  )
`

func optionalDate(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Format(time.DateOnly)
}

func (r *Repository) Movements(ctx context.Context, id int64, start, end time.Time, kind string, page, size int) (a.Movements, error) {
	args := []any{id, optionalDate(start), optionalDate(end), kind}
	result := a.Movements{Page: page, Size: size}
	opts := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, r.Pool, opts, func(tx pgx.Tx) error {
		const count = `
			SELECT count(*)` + historyFilter
		if err := tx.QueryRow(ctx, count, args...).Scan(&result.Total); err != nil {
			return err
		}
		const query = `
			WITH page AS (
				SELECT o.*` + historyFilter + `
				ORDER BY o.created_at DESC, o.id DESC
				LIMIT $5 OFFSET $6
			)
			SELECT
				o.id,
				o.type::text,
				(SELECT sum(amount)::bigint FROM ledger WHERE operation_id = o.id),
				o.created_at,
				o.attendance_id,
				o.order_id,
				o.original_operation_id,
				c.id,
				CASE o.type
					WHEN 'attendance_award' THEN format('Посещение: %s, %s, %s-я пара', s.name, to_char(l.lesson_date, 'DD.MM'), l.slot_no)
					WHEN 'attendance_reversal' THEN format('Исправление отметки: %s, %s', s.name, to_char(l.lesson_date, 'DD.MM'))
					WHEN 'order_purchase' THEN format('Покупка: %s, код %s', p.name, ord.pickup_code)
					WHEN 'order_cancel' THEN format('Отмена заказа: %s, код %s', p.name, ord.pickup_code)
					ELSE format('Возврат: %s, код %s', p.name, ord.pickup_code)
				END,
				CASE c.type
					WHEN 'attendance_reversal' THEN 'отметка исправлена'
					WHEN 'order_cancel' THEN 'заказ отменён'
					WHEN 'order_refund' THEN 'товар возвращён'
				END
			FROM page o
			LEFT JOIN operations c ON c.original_operation_id = o.id
			LEFT JOIN attendances a ON a.id = o.attendance_id
			LEFT JOIN lessons l ON l.id = a.lesson_id
			LEFT JOIN subjects s ON s.id = l.subject_id
			LEFT JOIN orders ord ON ord.id = o.order_id
			LEFT JOIN products p ON p.id = ord.product_id
			ORDER BY o.created_at DESC, o.id DESC
			`
		var err error
		result.Items, err = list[a.Movement](ctx, tx, query, append(args, size, (page-1)*size)...)
		return err
	})
	return result, classify(err)
}
