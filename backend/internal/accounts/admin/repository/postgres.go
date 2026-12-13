package repository

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	d "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
	s "github.com/goldendime/it_project/backend/internal/accounts/admin/service"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	db "github.com/goldendime/it_project/backend/internal/accounts/repository"
)

type Repository struct{ Pool *pgxpool.Pool }
type transaction struct{ pgx.Tx }

func (r Repository) Within(ctx context.Context, id int64, reason string, fn func(s.Tx) error) error {
	return db.Within(ctx, r.Pool, id, reason, func(tx pgx.Tx) error {
		// Avoid placing a stored full name into free-text audit reasons.
		if reason != "" {
			var containsName bool
			const query = `
				SELECT
				    EXISTS (
				        SELECT
				        FROM users
				        WHERE strpos(lower($1), lower(full_name)) > 0)
				    OR EXISTS (
				        SELECT
				        FROM teachers
				        WHERE strpos(lower($1), lower(full_name)) > 0)
			`
			if err := tx.QueryRow(ctx, query, reason).Scan(&containsName); err != nil {
				return err
			}
			if containsName {
				return a.Invalid("reason")
			}
		}
		return fn(transaction{tx})
	})
}
func (t transaction) List(ctx context.Context, kind string, f d.Filter) (d.Rows, error) {
	var sql string
	var args []any
	switch kind {
	case "users":
		const query = `
			SELECT
			    jsonb_build_object('id', u.id::text, 'email', u.email, 'full_name', u.full_name, 'is_active', u.is_active, 'roles', ARRAY (
			            SELECT r.code
			            FROM user_roles ur
			            JOIN roles r ON r.id = ur.role_id
			            WHERE ur.user_id = u.id ORDER BY r.code), 'group_id', st.group_id::text, 'teacher_id', t.id::text, 'must_change_password', u.must_change_password)
			FROM users u
			    LEFT JOIN students st ON st.id = u.id
			    LEFT JOIN teachers t ON t.user_id = u.id
			WHERE $3 = ''
			    OR strpos(lower(u.full_name), lower($3)) > 0
			    OR strpos(u.email, lower($3)) > 0
			    OR u.id::text = $3
			ORDER BY u.id
			LIMIT $1 OFFSET $2
		`
		sql = query
		args = []any{f.Limit, f.Offset, f.Search}
	case "teachers":
		const selectTeachersQuery = `
			SELECT
			    jsonb_build_object('id', id::text, 'teacher_guid', mai_code, 'full_name', full_name, 'user_id', user_id::text)
			FROM teachers
			WHERE $3 = ''
			    OR strpos(lower(full_name), lower($3)) > 0
			    OR mai_code = $3
			    OR id::text = $3
			ORDER BY full_name,
			    id
			LIMIT $1 OFFSET $2
		`
		sql = selectTeachersQuery
		args = []any{f.Limit, f.Offset, f.Search}
	case "parameters":
		const selectParametersQuery = `
			SELECT
			    jsonb_build_object('code', code, 'value', value, 'updated_by', updated_by::text, 'updated_at', updated_at)
			FROM parameters
			ORDER BY code
			LIMIT $1 OFFSET $2
		`
		sql = selectParametersQuery
		args = []any{f.Limit, f.Offset}
	case "audit":
		const selectAuditLogQuery = `
			SELECT
			    jsonb_build_object('id', id::text, 'table_name', table_name, 'record_id', record_id, 'action', action, 'old_value', old_value, 'new_value', new_value, 'user_id', user_id::text, 'db_user', db_user, 'changed_at', changed_at)
			FROM audit_log
			WHERE ($3 = '' OR table_name=$3) AND ($4=''
			    OR record_id = $4)
			    AND ($5 = '' OR action = $5)
			ORDER BY changed_at DESC,
			    id DESC
			LIMIT $1 OFFSET $2
		`
		sql = selectAuditLogQuery
		args = []any{f.Limit, f.Offset, f.Table, f.Record, f.Action}
	case "time-slots":
		const selectTimeSlotsQuery = `
			SELECT
			    jsonb_build_object('slot_no', slot_no, 'starts_at', to_char(starts_at, 'HH24:MI'), 'ends_at', to_char(ends_at, 'HH24:MI'))
			FROM time_slots
			ORDER BY slot_no
			LIMIT $1 OFFSET $2
		`
		sql = selectTimeSlotsQuery
		args = []any{f.Limit, f.Offset}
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
func (t transaction) ActorIsAdmin(ctx context.Context, id int64) (bool, error) {
	var ok bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM users u
		            JOIN user_roles ur ON ur.user_id = u.id
		            JOIN roles r ON r.id = ur.role_id
		        WHERE u.id = $1
		            AND u.is_active
		            AND NOT u.must_change_password
		            AND u.consent_at IS NOT NULL
		            AND r.code = 'admin')
	`
	err := t.QueryRow(ctx, query, id).Scan(&ok)
	return ok, err
}
func (t transaction) LockUser(ctx context.Context, id int64) (d.Target, error) {
	var u d.Target
	const query = `
		SELECT
		    u.id,
		    u.is_active,
		    u.must_change_password
		    OR u.consent_at IS NULL,
		    EXISTS (
		        SELECT
		        FROM user_roles ur
		            JOIN roles r ON r.id = ur.role_id
		        WHERE ur.user_id = u.id
		            AND r.code = 'teacher'),
		    u.email
		FROM users u
		WHERE u.id = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, id).Scan(&u.ID, &u.Active, &u.Pending, &u.Teacher, &u.Email)
	return u, err
}
func (t transaction) LockTeacher(ctx context.Context, id int64) (d.Teacher, error) {
	var v d.Teacher
	const query = `
		SELECT
		    id,
		    coalesce(user_id, 0)
		FROM teachers
		WHERE id = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, id).Scan(&v.ID, &v.UserID)
	return v, err
}
func (t transaction) LockGUID(ctx context.Context, guid string) (d.Teacher, error) {
	var v d.Teacher
	const query = `
		SELECT
		    id,
		    coalesce(user_id, 0)
		FROM teachers
		WHERE mai_code = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, guid).Scan(&v.ID, &v.UserID)
	return v, err
}
func (t transaction) AddTeacherUser(ctx context.Context, email, hash, name string) (int64, error) {
	var id int64
	const query = `
		INSERT INTO users(email, password_hash, full_name, must_change_password)
		    VALUES ($1, $2, $3, TRUE)
		RETURNING id
	`
	err := t.QueryRow(ctx, query, email, hash, name).Scan(&id)
	return id, err
}
func (t transaction) Attach(ctx context.Context, teacher, user int64) error {
	const query = `
		UPDATE teachers
		SET
		    user_id = $2
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, teacher, user)
	return err
}
func (t transaction) SetRole(ctx context.Context, id int64, role string, assign bool) error {
	if assign {
		const query = `
			INSERT INTO user_roles(user_id, role_id)
			SELECT
			    $1,
			    id
			FROM roles
			WHERE code = $2
			ON CONFLICT
			    DO NOTHING
		`
		_, err := t.Exec(ctx, query, id, role)
		return err
	}
	const query = `
		DELETE FROM user_roles
		WHERE user_id = $1
		    AND role_id =(
		        SELECT id
		        FROM roles
		        WHERE code = $2)
	`
	_, err := t.Exec(ctx, query, id, role)
	return err
}
func (t transaction) Detach(ctx context.Context, id int64) error {
	const query = `
		UPDATE teachers
		SET
		    user_id = NULL
		WHERE user_id = $1
	`
	_, err := t.Exec(ctx, query, id)
	return err
}
func (t transaction) ReplacePassword(ctx context.Context, id int64, hash string) error {
	const query = `
		UPDATE users
		SET
		    password_hash = $2
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, hash)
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
func (t transaction) Disable(ctx context.Context, id int64) error {
	const query = `
		UPDATE users
		SET
		    is_active = FALSE
		WHERE id = $1
		    AND is_active
	`
	_, err := t.Exec(ctx, query, id)
	return err
}
func (t transaction) Anonymize(ctx context.Context, id int64, email, name string) error {
	const query = `
		UPDATE teachers
		SET
		    user_id = NULL
		WHERE user_id = $1
	`
	if _, err := t.Exec(ctx, query, id); err != nil {
		return err
	}
	const updateUsersQuery = `
		UPDATE users
		SET
		    email = $2,
		    full_name = $3,
		    password_hash = 'disabled'
		WHERE id = $1
	`
	_, err := t.Exec(ctx, updateUsersQuery, id, email, name)
	return err
}
func (t transaction) SetParameter(ctx context.Context, code, value string, actor int64) error {
	const query = `
		UPDATE parameters
		SET
		    value = $2,
		    updated_by = $3,
		    updated_at = clock_timestamp()
		WHERE code = $1
	`
	tag, err := t.Exec(ctx, query, code, value, actor)
	if err == nil && tag.RowsAffected() == 0 {
		return a.ErrMissing
	}
	return err
}
func (t transaction) LockRoster(ctx context.Context) error {
	const query = `
		SELECT
		    pg_advisory_xact_lock(hashtext('attendance_roster'))
	`
	_, err := t.Exec(ctx, query)
	return err
}
func (t transaction) MoveStudent(ctx context.Context, id int64, group int) error {
	const query = `
		UPDATE students
		SET
		    group_id = $2
		WHERE id = $1
	`
	tag, err := t.Exec(ctx, query, id, group)
	if err == nil && tag.RowsAffected() == 0 {
		return a.ErrMissing
	}
	return err
}
func (t transaction) LockGroup(ctx context.Context, id int) (d.GroupState, error) {
	var g d.GroupState
	const query = `
		SELECT
		    number,
		    course
		FROM groups
		WHERE id = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, id).Scan(&g.Number, &g.Course)
	return g, err
}
func (t transaction) RenameGroup(ctx context.Context, id int, number string, course int) error {
	const query = `
		UPDATE groups
		SET
		    number = $2,
		    course = $3
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, number, course)
	return err
}
func (t transaction) LockSlot(ctx context.Context, n int) (bool, error) {
	var v int
	const query = `
		SELECT slot_no
		FROM time_slots
		WHERE slot_no = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, n).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
func (t transaction) SlotUsed(ctx context.Context, n int) (bool, error) {
	var b bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM lessons
		        WHERE slot_no = $1)
	`
	err := t.QueryRow(ctx, query, n).Scan(&b)
	return b, err
}
func (t transaction) SaveSlot(ctx context.Context, v d.Slot, create bool) error {
	const query = `
		UPDATE time_slots
		SET
		    starts_at = $2::text::time,
		    ends_at = $3::text::time
		WHERE slot_no = $1
	`
	sql := query
	if create {
		const query = `
			INSERT INTO time_slots(slot_no, starts_at, ends_at)
			    VALUES ($1, $2::text::time, $3::text::time)
		`
		sql = query
	}
	_, err := t.Exec(ctx, sql, v.Number, v.Start, v.End)
	return err
}
