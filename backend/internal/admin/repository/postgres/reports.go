package postgres

import (
	"context"
	"time"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/internal/admin/service"
)

// Report передаёт границы периода в формате календарных дат, чтобы часовой пояс
// соединения не смещал их на соседний день.
func (t transaction) Report(ctx context.Context, name string, q admin.ReportQuery) (admin.Rows, error) {
	from, to := q.From.Format(time.DateOnly), q.To.Format(time.DateOnly)
	switch name {
	case service.ReportSemester:
		const query = `
			SELECT to_jsonb(r)
			FROM semester_report($1::date, $2::date, NULLIF($3::integer, 0)) r
		`
		return t.collect(ctx, query, from, to, q.GroupID)

	case service.ReportGroupRanking:
		return t.groupRanking(ctx, from, to, q)

	case service.ReportAttendanceMonthly:
		return t.attendanceMonthly(ctx, from, to, q)

	default:
		return nil, admin.ErrMissing
	}
}

// В рейтинг попадают только группы с достаточным количеством отметок.
// Места и среднее считаем до применения пагинации.
func (t transaction) groupRanking(ctx context.Context, from, to string, q admin.ReportQuery) (admin.Rows, error) {
	const query = `
		WITH by_group AS (
		    SELECT
		        f.group_id,
		        count(*) AS marks,
		        count(*) FILTER (WHERE f.status = 'present') AS present,
		        count(*) FILTER (WHERE f.status = 'present')::numeric / count(*) AS rate
		    FROM m_attendance_facts f
		    WHERE f.lesson_date >= $1::date
		        AND f.lesson_date < $2::date
		    GROUP BY f.group_id
		    HAVING count(*) >= $3::integer
		)
		SELECT jsonb_build_object(
		    'place', rank() OVER (ORDER BY b.rate DESC),
		    'place_in_course', rank() OVER (PARTITION BY g.course ORDER BY b.rate DESC),
		    'group_id', g.id::text,
		    'group_number', g.number,
		    'course', g.course,
		    'marks', b.marks,
		    'present', b.present,
		    'rate_pct', round(100 * b.rate, 1),
		    'vs_average_pp', round(100 * (b.rate - avg(b.rate) OVER ()), 1)
		)
		FROM by_group b
		JOIN m_groups g ON g.id = b.group_id
		ORDER BY b.rate DESC, g.number
		LIMIT $4 OFFSET $5
	`
	return t.collect(ctx, query, from, to, q.MinMarks, q.Limit, q.Offset)
}

// Сортировку выбираем из известных полей. Месяц и номер группы обеспечивают
// одинаковый порядок страниц при равных значениях основной сортировки.
func (t transaction) attendanceMonthly(ctx context.Context, from, to string, q admin.ReportQuery) (admin.Rows, error) {
	const query = `
		SELECT jsonb_build_object(
		    'group_id', group_id::text,
		    'group_number', group_number,
		    'course', course,
		    'month', month,
		    'marks', marks,
		    'present', present,
		    'absent', absent,
		    'rate_pct', rate_pct,
		    'refreshed_at', refreshed_at
		)
		FROM mv_attendance_by_group_month
		WHERE month >= date_trunc('month', $1::date)
		    AND month < $2::date
		    AND ($3::integer = 0 OR group_id = $3)
		ORDER BY
		    CASE WHEN $4 = 'rate_pct' AND NOT $5 THEN rate_pct END ASC,
		    CASE WHEN $4 = 'rate_pct' AND $5 THEN rate_pct END DESC,
		    CASE WHEN $4 = 'group_number' AND NOT $5 THEN group_number END ASC,
		    CASE WHEN $4 = 'group_number' AND $5 THEN group_number END DESC,
		    CASE WHEN $4 IN ('', 'month') AND $5 THEN month END DESC,
		    month,
		    group_number
		LIMIT $6 OFFSET $7
	`
	return t.collect(ctx, query, from, to, q.GroupID, q.Sort, q.Desc, q.Limit, q.Offset)
}

// RefreshAttendance вызывает функцию владельца представления и возвращает время пересчёта.
func (t transaction) RefreshAttendance(ctx context.Context) (time.Time, error) {
	const query = `
		SELECT refresh_attendance_by_group_month()
	`
	var at time.Time
	err := t.QueryRow(ctx, query).Scan(&at)

	return at, err
}
