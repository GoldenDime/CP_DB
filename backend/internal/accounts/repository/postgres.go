package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	"github.com/goldendime/it_project/backend/internal/accounts/service"
)

type Repository struct{ Pool *pgxpool.Pool }
type transaction struct{ pgx.Tx }
type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func Map(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return a.ErrMissing
	}
	var e *pgconn.PgError
	if errors.As(err, &e) {
		switch e.Code {
		case "23505":
			if e.ConstraintName == "users_email_key" {
				return a.Fail(409, "email_taken")
			}
			return a.Fail(409, "conflict")
		case "23503", "23514", "22001", "22007", "22008", "22P02", "22023":
			return a.Fail(422, "validation_failed")
		case "40P01", "40001", "55P03":
			return a.Fail(503, "busy_retry")
		case "57014":
			return a.Fail(503, "db_timeout")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return a.Fail(503, "db_timeout")
	}
	var connect *pgconn.ConnectError
	if errors.As(err, &connect) || pgconn.SafeToRetry(err) {
		return a.Fail(503, "db_unavailable")
	}
	return err
}
func Within(ctx context.Context, p *pgxpool.Pool, id int64, reason string, fn func(pgx.Tx) error) error {
	var err error
	for i := 0; i < 4; i++ {
		err = pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
			if id != 0 {
				const query = `
					SELECT
					    set_config('app.user_id', $1, TRUE),
					    set_config('app.reason', $2, TRUE)
				`
				if _, err := tx.Exec(ctx, query, a.ID(id), reason); err != nil {
					return err
				}
			}
			return fn(tx)
		})
		var e *pgconn.PgError
		if !errors.As(err, &e) || (e.Code != "40P01" && e.Code != "40001") {
			break
		}
	}
	return Map(err)
}
func (r Repository) Within(ctx context.Context, id int64, fn func(service.Tx) error) error {
	return Within(ctx, r.Pool, id, "", func(tx pgx.Tx) error { return fn(transaction{tx}) })
}
func (t transaction) Domains(ctx context.Context) ([]string, error) {
	var s string
	const query = `
		SELECT value
		FROM parameters
		WHERE code = 'email_domains'
	`
	err := t.QueryRow(ctx, query).Scan(&s)
	return strings.Split(s, ","), err
}
func (t transaction) CodeMinutes(ctx context.Context) (int, error) {
	var i int
	const query = `
		SELECT
		    value::int
		FROM parameters
		WHERE code = 'code_window_minutes'
	`
	err := t.QueryRow(ctx, query).Scan(&i)
	return i, err
}

func scanAccount(row pgx.Row) (a.Account, error) {
	var u a.Account
	err := row.Scan(&u.ID, &u.Hash, &u.Active, &u.Pending)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, a.ErrMissing
	}
	return u, err
}

func (r Repository) AccountByID(ctx context.Context, id int64) (a.Account, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		(must_change_password
		        OR consent_at IS NULL)
		FROM users
		WHERE id = $1
	`
	u, err := scanAccount(r.Pool.QueryRow(ctx, query, id))
	return u, Map(err)
}

func findAccount(ctx context.Context, q queryer, email string) (a.Account, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		(must_change_password
		        OR consent_at IS NULL)
		FROM users
		WHERE email = $1
	`
	return scanAccount(q.QueryRow(ctx, query, email))
}

func (r Repository) FindAccount(ctx context.Context, email string) (a.Account, error) {
	u, err := findAccount(ctx, r.Pool, email)
	return u, Map(err)
}

func (t transaction) FindAccount(ctx context.Context, email string) (a.Account, error) {
	return findAccount(ctx, t, email)
}

func (t transaction) LockAccount(ctx context.Context, id int64) (a.Account, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		(must_change_password
		        OR consent_at IS NULL)
		FROM users
		WHERE id = $1
		FOR UPDATE
	`
	return scanAccount(t.QueryRow(ctx, query, id))
}

func (t transaction) LockAccountByEmail(ctx context.Context, email string) (a.Account, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		(must_change_password
		        OR consent_at IS NULL)
		FROM users
		WHERE email = $1
		FOR UPDATE
	`
	return scanAccount(t.QueryRow(ctx, query, email))
}

func (t transaction) LockCode(ctx context.Context, email, purpose string) (a.Code, error) {
	var v a.Code
	const query = `
		SELECT
		    code_mac,
		    issued_at,
		    expires_at,
		    consumed_at,
		    code_failures,
		    window_failures,
		    failure_window_start,
		    failure_window_end
		FROM auth_codes
		WHERE email = $1
		    AND purpose = $2
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, email, purpose).Scan(&v.Mac, &v.Issued, &v.Expires, &v.Consumed, &v.Failures, &v.WindowFailures, &v.WindowStart, &v.WindowEnd)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, a.ErrMissing
	}
	return v, err
}
func (t transaction) CreateCode(ctx context.Context, email, purpose string, v a.Code) (bool, error) {
	const query = `
		INSERT INTO auth_codes(email, purpose, code_mac, issued_at, expires_at)
		    VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT
		    DO NOTHING
	`
	tag, err := t.Exec(ctx, query, email, purpose, v.Mac, v.Issued, v.Expires)
	return tag.RowsAffected() != 0, err
}
func (t transaction) Reissue(ctx context.Context, email, purpose string, v a.Code) error {
	const query = `
		UPDATE auth_codes
		SET
		    issued_at = $3,
		    expires_at = $4,
		    code_mac = $5,
		    consumed_at = NULL,
		    code_failures = 0
		WHERE email = $1
		    AND purpose = $2
	`
	_, err := t.Exec(ctx, query, email, purpose, v.Issued, v.Expires, v.Mac)
	return err
}
func (t transaction) RecordFailure(ctx context.Context, email, purpose string, v a.Code) error {
	const query = `
		UPDATE auth_codes
		SET
		    code_failures = $3,
		    window_failures = $4,
		    failure_window_start = $5,
		    failure_window_end = $6
		WHERE email = $1
		    AND purpose = $2
	`
	_, err := t.Exec(ctx, query, email, purpose, v.Failures, v.WindowFailures, v.WindowStart, v.WindowEnd)
	return err
}
func (t transaction) Consume(ctx context.Context, email, purpose string, now time.Time) error {
	const query = `
		UPDATE auth_codes
		SET
		    consumed_at = $3,
		    code_mac = $4
		WHERE email = $1
		    AND purpose = $2
	`
	_, err := t.Exec(ctx, query, email, purpose, now, make([]byte, 32))
	return err
}
func (t transaction) InsertUser(ctx context.Context, email, hash, name, version string, now time.Time) (int64, error) {
	var id int64
	const query = `
		INSERT INTO users(email, password_hash, full_name, consent_at, consent_version)
		    VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`
	err := t.QueryRow(ctx, query, email, hash, name, now, version).Scan(&id)
	return id, err
}
func (t transaction) SetActor(ctx context.Context, id int64) error {
	const query = `
		SELECT
		    set_config('app.user_id', $1, TRUE)
	`
	_, err := t.Exec(ctx, query, a.ID(id))
	return err
}
func (t transaction) SetPassword(ctx context.Context, id int64, hash string) error {
	const query = `
		UPDATE users
		SET
		    password_hash = $2
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, hash)
	return err
}
func (t transaction) SetOnboarding(ctx context.Context, id int64, hash, version string, now time.Time) error {
	const query = `
		UPDATE users
		SET
		    password_hash = $2,
		    must_change_password = FALSE,
		    consent_at = $3,
		    consent_version = $4
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, hash, now, version)
	return err
}
func (t transaction) Revoke(ctx context.Context, id int64) error {
	const query = `
		DELETE FROM sessions
		WHERE user_id = $1
	`
	_, err := t.Exec(ctx, query, id)
	return err
}
func (t transaction) ValidSession(ctx context.Context, id int64, key []byte, now time.Time) (bool, error) {
	var b bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		            1
		        FROM sessions
		        WHERE user_id = $1
		            AND token_hash = $2
		            AND expires_at > $3)
	`
	err := t.QueryRow(ctx, query, id, key, now).Scan(&b)
	return b, err
}
func (t transaction) AddSession(ctx context.Context, id int64, key []byte, now, expires time.Time) error {
	const query = `
		INSERT INTO sessions(token_hash, user_id, created_at, last_seen_at, expires_at)
		    VALUES ($1, $2, $3, $3, $4)
	`
	_, err := t.Exec(ctx, query, key, id, now, expires)
	return err
}
func (r Repository) Session(ctx context.Context, key []byte) (a.SessionState, error) {
	var state a.SessionState
	p := &state.Profile
	const query = `
		SELECT
		    u.id,
		    u.email,
		    u.full_name,
		    ARRAY (
		        SELECT
		            r.code::text
		        FROM roles r
		            JOIN user_roles ur ON ur.role_id = r.id
		        WHERE ur.user_id = u.id
		        ORDER BY r.code),
		        st.id::text,
		        st.group_id::text,
		        t.id::text,
		        split_part(u.email, '@', 2) = split_part(d.value, ',', 1),
		        se.expires_at,
		        se.last_seen_at,
		        u.is_active,
		(u.must_change_password
		            OR u.consent_at IS NULL)
		FROM sessions se
		    JOIN users u ON u.id = se.user_id
		    LEFT JOIN students st ON st.id = u.id
		    LEFT JOIN teachers t ON t.user_id = u.id
		    JOIN parameters d ON d.code = 'email_domains'
		WHERE se.token_hash = $1
	`
	err := r.Pool.QueryRow(ctx, query, key).
		Scan(&p.ID, &p.Email, &p.FullName, &p.Roles, &p.StudentID, &p.GroupID, &p.TeacherID, &p.StudentDomain, &state.Expires, &state.LastSeen, &state.Active, &state.Pending)
	return state, Map(err)
}
func (r Repository) Touch(ctx context.Context, key []byte, now, expires time.Time) error {
	const query = `
		UPDATE sessions
		SET
		    last_seen_at = $2,
		    expires_at = $3
		WHERE token_hash = $1
		    AND last_seen_at < $4
		    AND expires_at > $2
	`
	_, err := r.Pool.Exec(ctx, query, key, now, expires, now.Add(-time.Hour))
	return Map(err)
}
func (r Repository) Logout(ctx context.Context, key []byte) error {
	const query = `
		DELETE FROM sessions
		WHERE token_hash = $1
	`
	_, err := r.Pool.Exec(ctx, query, key)
	return Map(err)
}
func (r Repository) Faculties(ctx context.Context) ([]a.Faculty, error) {
	const query = `
		SELECT
		    id,
		    name,
		    mai_code
		FROM faculties
		ORDER BY name,
		    id
	`
	rows, err := r.Pool.Query(ctx, query)
	if err != nil {
		return nil, Map(err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[a.Faculty])
}
func (r Repository) Groups(ctx context.Context, faculty, course int) ([]a.Group, error) {
	const query = `
		SELECT
		    id,
		    number,
		    course,
		    faculty_id
		FROM groups
		WHERE ($1::int = 0
		    OR faculty_id = $1)
		AND ($2::int = 0
		    OR course = $2)
		ORDER BY number,
		    id
	`
	rows, err := r.Pool.Query(ctx, query, faculty, course)
	if err != nil {
		return nil, Map(err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[a.Group])
}
func (t transaction) LockRoster(ctx context.Context) error {
	const query = `
		SELECT
		    pg_advisory_xact_lock(hashtext('attendance_roster'))
	`
	_, err := t.Exec(ctx, query)
	return err
}
func (t transaction) StudentGroup(ctx context.Context, id int64) (int, error) {
	var g int
	const query = `
		SELECT group_id
		FROM students
		WHERE id = $1
	`
	err := t.QueryRow(ctx, query, id).Scan(&g)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, a.ErrMissing
	}
	return g, err
}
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
