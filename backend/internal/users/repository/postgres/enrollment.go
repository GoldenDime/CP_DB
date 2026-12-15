package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Faculties читает справочник факультетов по названию.
func (r Repository) Faculties(ctx context.Context) ([]users.Faculty, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const query = `
		SELECT
		    id,
		    name,
		    mai_code
		FROM faculties
		ORDER BY name, id
	`
	rows, err := r.Pool.Query(ctx, query)
	if err != nil {
		return nil, queryError(err)
	}

	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[users.Faculty])
	return items, queryError(err)
}

// Groups возвращает группы по номеру с необязательными фильтрами.
func (r Repository) Groups(ctx context.Context, faculty, course int) ([]users.Group, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const query = `
		SELECT
		    id,
		    number,
		    course,
		    faculty_id
		FROM groups
		WHERE ($1::int = 0 OR faculty_id = $1)
		    AND ($2::int = 0 OR course = $2)
		ORDER BY number, id
	`
	rows, err := r.Pool.Query(ctx, query, faculty, course)
	if err != nil {
		return nil, queryError(err)
	}

	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[users.Group])
	return items, queryError(err)
}

// LockRoster согласует зачисление с изменениями состава ведомости.
func (t transaction) LockRoster(ctx context.Context) error {
	const query = `
		SELECT pg_advisory_xact_lock(hashtext('attendance_roster'))
	`
	_, err := t.Exec(ctx, query)
	return err
}

// StudentGroup возвращает группу или ErrMissing, если профиль студента ещё не создан.
func (t transaction) StudentGroup(ctx context.Context, id int64) (int, error) {
	var g int
	const query = `
		SELECT group_id
		FROM students
		WHERE id = $1
	`
	err := t.QueryRow(ctx, query, id).Scan(&g)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, users.ErrMissing
	}

	return g, err
}

// Enroll записывает профиль и нулевой баланс в той же транзакции.
func (t transaction) Enroll(ctx context.Context, id int64, group int) error {
	const query = `
		INSERT INTO students(id, group_id)
		    VALUES ($1, $2)
	`

	if _, err := t.Exec(ctx, query, id, group); err != nil {
		return err
	}

	const insertBalancesQuery = `
		INSERT INTO balances(student_id)
		    VALUES ($1)
	`
	_, err := t.Exec(ctx, insertBalancesQuery, id)
	return err
}
