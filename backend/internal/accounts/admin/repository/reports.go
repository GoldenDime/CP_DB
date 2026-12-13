package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	d "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
	s "github.com/goldendime/it_project/backend/internal/accounts/admin/service"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	db "github.com/goldendime/it_project/backend/internal/accounts/repository"
)

// Report runs one analytical query. Every query returns one JSON object per row.
func (t transaction) Report(ctx context.Context, name string, q d.ReportQuery) (d.Rows, error) {
	var sql string
	var args []any
	// Dates go to PostgreSQL as text so the session time zone cannot shift them.
	from, to := q.From.Format(time.DateOnly), q.To.Format(time.DateOnly)
	switch name {
	case s.ReportSemester:
		// The database function validates the period and raises 22023 on bad input.
		const query = `
			SELECT
			    to_jsonb(r)
			FROM semester_report($1::date, $2::date, nullif($3::integer, 0)) r
		`
		sql = query
		args = []any{from, to, q.GroupID}
	case s.ReportGroupRanking:
		// Same steps as db/reports/01_group_attendance_rank.sql.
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
			SELECT
			    jsonb_build_object('place', rank() OVER (ORDER BY b.rate DESC), 'place_in_course', rank() OVER (PARTITION BY g.course ORDER BY b.rate DESC), 'group_id', g.id::text, 'group_number', g.number, 'course', g.course, 'marks', b.marks, 'present', b.present, 'rate_pct', round(100 * b.rate, 1), 'vs_average_pp', round(100 * (b.rate - avg(b.rate) OVER ()), 1))
			FROM by_group b
			    JOIN m_groups g ON g.id = b.group_id
			ORDER BY b.rate DESC,
			    g.number
			LIMIT $4 OFFSET $5
		`
		sql = query
		args = []any{from, to, q.MinMarks, q.Limit, q.Offset}
	case s.ReportAttendanceMonthly:
		// Reads the materialized view; refreshed_at tells how fresh the numbers are.
		// Sorting is chosen by a whitelisted name, so no SQL text is built from input.
		const query = `
			SELECT
			    jsonb_build_object('group_id', group_id::text, 'group_number', group_number, 'course', course, 'month', month, 'marks', marks, 'present', present, 'absent', absent, 'rate_pct', rate_pct, 'refreshed_at', refreshed_at)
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
		sql = query
		args = []any{from, to, q.GroupID, q.Sort, q.Desc, q.Limit, q.Offset}
	default:
		return nil, a.ErrMissing
	}
	rows, err := t.Query(ctx, sql, args...)
	if err != nil {
		return nil, db.Map(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	return out, db.Map(err)
}

// RefreshAttendance recomputes mv_attendance_by_group_month through the owner's function.
func (t transaction) RefreshAttendance(ctx context.Context) (time.Time, error) {
	var at time.Time
	const query = `
		SELECT
		    refresh_attendance_by_group_month()
	`
	err := t.QueryRow(ctx, query).Scan(&at)
	return at, db.Map(err)
}
