package postgres

import (
	"context"
	"errors"
	"slices"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	"github.com/jackc/pgx/v5"
)

func (s *Repository) ImportUnderLease(ctx context.Context, load func(context.Context) (a.Schedule, error), apply func(context.Context, service.ImportTx, a.Schedule) error) error {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// Closing the dedicated session releases the advisory lock on every exit path.
	session := conn.Hijack()
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = session.Close(closeCtx)
	}()
	var ok bool
	const lockQuery = `
		SELECT
		    pg_try_advisory_lock(hashtext('mai.import'))
	`
	if err = session.QueryRow(ctx, lockQuery).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return a.ErrBusy
	}
	loadCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type fetched struct {
		schedule a.Schedule
		err      error
	}
	ready := make(chan fetched, 1)
	go func() { v, e := load(loadCtx); ready <- fetched{v, e} }()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case d := <-ready:
			if d.err != nil {
				return d.err
			}
			return pgx.BeginFunc(ctx, session, func(tx pgx.Tx) error { return apply(ctx, importTx{tx}, d.schedule) })
		case <-tick.C:
			if err = session.Ping(ctx); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type importTx struct{ tx pgx.Tx }

func (r importTx) Slots(ctx context.Context) (map[string]int, error) {
	const query = `
		SELECT
		    to_char(starts_at, 'HH24:MI:SS'),
		    slot_no
		FROM time_slots
		ORDER BY slot_no FOR SHARE
	`
	rows, err := r.tx.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var t string
		var slot int
		if err = rows.Scan(&t, &slot); err != nil {
			return nil, err
		}
		out[t] = slot
	}
	return out, rows.Err()
}
func (r importTx) Group(ctx context.Context, g a.Group) (int, bool, error) {
	var faculty, id int
	const getFaculty = `
		SELECT id
		FROM faculties
		WHERE (mai_code = $1
		    AND $1 <> '')
		    OR name = $2
		ORDER BY (mai_code = $1) DESC NULLS LAST
		LIMIT 1
	`
	err := r.tx.QueryRow(ctx, getFaculty, g.FacultyCode, g.Faculty).Scan(&faculty)
	if errors.Is(err, pgx.ErrNoRows) {
		const insert = `
			INSERT INTO faculties(name, mai_code)
			    VALUES ($1, nullif($2, ''))
			RETURNING id
		`
		err = r.tx.QueryRow(ctx, insert, g.Faculty, g.FacultyCode).Scan(&faculty)
	} else if err == nil {
		const update = `
			UPDATE faculties
			SET
			    name = $2,
			    mai_code = coalesce(nullif($3, ''), mai_code)
			WHERE id = $1
			    AND (name IS DISTINCT FROM $2
			        OR ($3 <> ''
			            AND mai_code IS DISTINCT FROM $3))
		`
		_, err = r.tx.Exec(ctx, update, faculty, g.Faculty, g.FacultyCode)
	}
	if err != nil {
		return 0, false, err
	}
	const put = `
		INSERT INTO groups (number, course, faculty_id)
		    VALUES ($1, $2, $3)
		ON CONFLICT (number)
		    DO UPDATE SET
		        course = excluded.course,
		        faculty_id = excluded.faculty_id
		    WHERE (groups.course, groups.faculty_id) IS DISTINCT FROM (excluded.course,
		        excluded.faculty_id)
		RETURNING id
	`
	err = r.tx.QueryRow(ctx, put, g.Number, g.Course, faculty).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		const get = `
			SELECT id
			FROM groups
			WHERE number = $1
		`
		err = r.tx.QueryRow(ctx, get, g.Number).Scan(&id)
		return id, false, err
	}
	return id, true, err
}
func (r importTx) Teacher(ctx context.Context, guid, name string) (int, bool, error) {
	const query = `
		INSERT INTO teachers(mai_code, full_name)
		    VALUES ($1, $2)
		ON CONFLICT (mai_code)
		    DO UPDATE SET
		        full_name = excluded.full_name
		    WHERE teachers.full_name IS DISTINCT FROM excluded.full_name
		    RETURNING id
	`
	var id int
	err := r.tx.QueryRow(ctx, query, guid, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		const get = `
			SELECT id
			FROM teachers
			WHERE mai_code = $1
		`
		err = r.tx.QueryRow(ctx, get, guid).Scan(&id)
		return id, false, err
	}
	return id, true, err
}
func (r importTx) Subject(ctx context.Context, name string) (int, bool, error) {
	const query = `
		INSERT INTO subjects(name)
		    VALUES ($1)
		ON CONFLICT (name)
		    DO NOTHING
		RETURNING id
	`
	var id int
	err := r.tx.QueryRow(ctx, query, name).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		const get = `
			SELECT id
			FROM subjects
			WHERE name = $1
		`
		err = r.tx.QueryRow(ctx, get, name).Scan(&id)
		return id, false, err
	}
	return id, true, err
}
func (r importTx) Lesson(ctx context.Context, row a.ScheduledLesson, teacher, subject, slot int, groups []int) (bool, bool, error) {
	const find = `
		SELECT
		    id,
		    kind::text,
		    coalesce(room, ''),
		    subject_id,
		    ARRAY (
		        SELECT group_id
		        FROM lesson_groups lg
		        WHERE lg.lesson_id = l.id
		        ORDER BY group_id)
		FROM lessons l
		WHERE teacher_id = $1
		    AND lesson_date = $2::date
		    AND slot_no = $3
		FOR UPDATE
	`
	var id int64
	var kind, room string
	var oldSubject int
	var oldGroups []int
	err := r.tx.QueryRow(ctx, find, teacher, row.Date, slot).Scan(&id, &kind, &room, &oldSubject, &oldGroups)
	if err == nil {
		return true, kind != row.Kind || oldSubject != subject || room != row.Room || !slices.Equal(groups, oldGroups), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, false, err
	}
	const create = `
		INSERT INTO lessons(lesson_date, kind, room, teacher_id, subject_id, slot_no)
		    VALUES ($1::date, $2, nullif($3, ''), $4, $5, $6)
		RETURNING id
	`
	if err = r.tx.QueryRow(ctx, create, row.Date, row.Kind, row.Room, teacher, subject, slot).Scan(&id); err != nil {
		return false, false, err
	}
	const link = `
		INSERT INTO lesson_groups(lesson_id, group_id)
		SELECT
		    $1,
		    unnest($2::integer[])
	`
	_, err = r.tx.Exec(ctx, link, id, groups)
	return false, false, err
}
