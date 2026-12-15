package postgres

import (
	"context"
	"errors"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	"github.com/jackc/pgx/v5"
)

func (s *Repository) ImportUnderLease(
	ctx context.Context,
	load func(context.Context) (a.Schedule, error),
	apply func(context.Context, service.ImportTx, a.Schedule) error,
) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}

	// Отдельное соединение закрываем при любом выходе, освобождая блокировку импорта.
	session := conn.Hijack()
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = session.Close(closeCtx)
	}()

	var ok bool
	const lockQuery = `
		SELECT pg_try_advisory_lock(hashtext('mai.import'))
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
	go func() {
		data, err := load(loadCtx)
		ready <- fetched{schedule: data, err: err}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()

	for {
		select {
		case d := <-ready:
			if d.err != nil {
				return d.err
			}

			// Запись идёт через соединение с блокировкой. Потеря соединения
			// исключает фиксацию загрузки после старта другого импорта.
			return pgx.BeginFunc(ctx, session, func(tx pgx.Tx) error {
				return apply(ctx, importTx{tx}, d.schedule)
			})

		case <-tick.C:
			pingCtx, stop := context.WithTimeout(ctx, 3*time.Second)
			pingErr := session.Ping(pingCtx)
			stop()
			if pingErr != nil {
				return pingErr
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
		ORDER BY slot_no
		FOR SHARE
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
		WHERE (mai_code = $1 AND $1 <> '')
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
		    WHERE (groups.course, groups.faculty_id)
		        IS DISTINCT FROM (excluded.course, excluded.faculty_id)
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

func (r importTx) FindLesson(ctx context.Context, key service.LessonKey) (*service.LessonDetails, error) {
	const query = `
		SELECT
		    l.subject_id,
		    l.kind::text,
		    COALESCE(l.room, ''),
		    ARRAY (
		        SELECT group_id
		        FROM lesson_groups lg
		        WHERE lg.lesson_id = l.id
		        ORDER BY group_id
		    )
		FROM lessons l
		WHERE l.teacher_id = $1
		    AND l.lesson_date = $2::date
		    AND l.slot_no = $3
		FOR UPDATE
	`
	var old service.LessonDetails
	err := r.tx.QueryRow(ctx, query, key.TeacherID, key.Date, key.Slot).Scan(
		&old.SubjectID, &old.Kind, &old.Room, &old.Groups,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &old, nil
}

// CreateLesson связывает группы только с ID из RETURNING. У импорта нет
// отдельного метода добавления групп к ранее созданному занятию.
func (r importTx) CreateLesson(ctx context.Context, key service.LessonKey, details service.LessonDetails) error {
	if len(details.Groups) == 0 {
		return errors.New("lesson without groups")
	}

	const query = `
		WITH created AS (
		    INSERT INTO lessons (lesson_date, kind, room, teacher_id, subject_id, slot_no)
		    VALUES ($1::date, $2, NULLIF($3, ''), $4, $5, $6)
		    RETURNING id
		)
		INSERT INTO lesson_groups (lesson_id, group_id)
		SELECT created.id, g.group_id
		FROM created
		CROSS JOIN unnest($7::integer[]) AS g(group_id)
	`
	tag, err := r.tx.Exec(ctx, query, key.Date, details.Kind, details.Room, key.TeacherID, details.SubjectID, key.Slot, details.Groups)
	if err != nil {
		return err
	}

	if tag.RowsAffected() != int64(len(details.Groups)) {
		return errors.New("incomplete lesson groups")
	}

	return nil
}
