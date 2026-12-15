package postgres

import (
	"context"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

func (t transaction) LockUser(ctx context.Context, id int64) (admin.Target, error) {
	var u admin.Target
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

func (t transaction) GrantRole(ctx context.Context, change admin.RoleChange) error {
	const query = `
		INSERT INTO user_roles (user_id, role_id)
		SELECT $1, id
		FROM roles
		WHERE code = $2
		ON CONFLICT DO NOTHING
	`
	_, err := t.Exec(ctx, query, change.UserID, change.Role)
	return err
}

func (t transaction) RevokeRole(ctx context.Context, change admin.RoleChange) error {
	const query = `
		DELETE FROM user_roles
		WHERE user_id = $1
		    AND role_id = (SELECT id FROM roles WHERE code = $2)
	`
	_, err := t.Exec(ctx, query, change.UserID, change.Role)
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

func (t transaction) RevokeSessions(ctx context.Context, id int64) error {
	const query = `
		DELETE FROM sessions
		WHERE user_id = $1
	`
	_, err := t.Exec(ctx, query, id)
	return err
}

func (t transaction) Anonymize(ctx context.Context, id int64, email string) error {
	const query = `
		UPDATE users
		SET
		    email = $2,
		    full_name = 'Удалённый пользователь',
		    password_hash = 'disabled'
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, email)
	return err
}
