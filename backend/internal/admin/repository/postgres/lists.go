package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

// List выбирает только заранее заданные запросы. Имя ресурса не подставляется в SQL.
func (t transaction) List(ctx context.Context, kind string, filter admin.Filter) (admin.Rows, error) {
	switch kind {
	case "users":
		return t.users(ctx, filter)
	case "teachers":
		return t.teachers(ctx, filter)
	case "parameters":
		return t.parameters(ctx, filter)
	case "audit":
		return t.audit(ctx, filter)
	case "time-slots":
		return t.timeSlots(ctx, filter)
	default:
		return nil, admin.ErrMissing
	}
}

// В разных справочниках разные поля. Каждый запрос явно задаёт разрешённые для выдачи данные.
func (t transaction) collect(ctx context.Context, query string, args ...any) (admin.Rows, error) {
	rows, err := t.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
}

func (t transaction) users(ctx context.Context, f admin.Filter) (admin.Rows, error) {
	const query = `
		SELECT jsonb_build_object(
		    'id', u.id::text,
		    'email', u.email,
		    'full_name', u.full_name,
		    'is_active', u.is_active,
		    'roles', ARRAY (
		        SELECT r.code
		        FROM user_roles ur
		        JOIN roles r ON r.id = ur.role_id
		        WHERE ur.user_id = u.id
		        ORDER BY r.code
		    ),
		    'group_id', st.group_id::text,
		    'teacher_id', t.id::text,
		    'must_change_password', u.must_change_password
		)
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
	return t.collect(ctx, query, f.Limit, f.Offset, f.Search)
}

func (t transaction) teachers(ctx context.Context, f admin.Filter) (admin.Rows, error) {
	const query = `
		SELECT jsonb_build_object(
		    'id', id::text,
		    'teacher_guid', mai_code,
		    'full_name', full_name,
		    'user_id', user_id::text
		)
		FROM teachers
		WHERE $3 = ''
		    OR strpos(lower(full_name), lower($3)) > 0
		    OR mai_code = $3
		    OR id::text = $3
		ORDER BY full_name, id
		LIMIT $1 OFFSET $2
	`
	return t.collect(ctx, query, f.Limit, f.Offset, f.Search)
}

func (t transaction) parameters(ctx context.Context, f admin.Filter) (admin.Rows, error) {
	const query = `
		SELECT jsonb_build_object(
		    'code', code,
		    'value', value,
		    'updated_by', updated_by::text,
		    'updated_at', updated_at
		)
		FROM parameters
		ORDER BY code
		LIMIT $1 OFFSET $2
	`
	return t.collect(ctx, query, f.Limit, f.Offset)
}

func (t transaction) audit(ctx context.Context, f admin.Filter) (admin.Rows, error) {
	const query = `
		SELECT jsonb_build_object(
		    'id', id::text,
		    'table_name', table_name,
		    'record_id', record_id,
		    'action', action,
		    'old_value', old_value,
		    'new_value', new_value,
		    'user_id', user_id::text,
		    'db_user', db_user,
		    'changed_at', changed_at
		)
		FROM audit_log
		WHERE ($3 = '' OR table_name = $3)
		    AND ($4 = '' OR record_id = $4)
		    AND ($5 = '' OR action = $5)
		ORDER BY changed_at DESC, id DESC
		LIMIT $1 OFFSET $2
	`
	return t.collect(ctx, query, f.Limit, f.Offset, f.Table, f.Record, f.Action)
}

func (t transaction) timeSlots(ctx context.Context, f admin.Filter) (admin.Rows, error) {
	const query = `
		SELECT jsonb_build_object(
		    'slot_no', slot_no,
		    'starts_at', to_char(starts_at, 'HH24:MI'),
		    'ends_at', to_char(ends_at, 'HH24:MI')
		)
		FROM time_slots
		ORDER BY slot_no
		LIMIT $1 OFFSET $2
	`
	return t.collect(ctx, query, f.Limit, f.Offset)
}
