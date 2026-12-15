package postgres

import (
	"context"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

func (t transaction) LockTeacher(ctx context.Context, id int64) (admin.Teacher, error) {
	var v admin.Teacher
	const query = `
		SELECT
		    id,
		    COALESCE(user_id, 0)
		FROM teachers
		WHERE id = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, id).Scan(&v.ID, &v.UserID)

	return v, err
}

func (t transaction) LockTeacherByGUID(ctx context.Context, guid string) (admin.Teacher, error) {
	var v admin.Teacher
	const query = `
		SELECT
		    id,
		    COALESCE(user_id, 0)
		FROM teachers
		WHERE mai_code = $1
		FOR UPDATE
	`
	err := t.QueryRow(ctx, query, guid).Scan(&v.ID, &v.UserID)

	return v, err
}

func (t transaction) AddTeacherUser(ctx context.Context, user admin.TeacherUser) (int64, error) {
	var id int64
	const query = `
		INSERT INTO users(email, password_hash, full_name, must_change_password)
		VALUES ($1, $2, $3, TRUE)
		RETURNING id
	`
	err := t.QueryRow(ctx, query, user.Email, user.PasswordHash, user.Name).Scan(&id)

	return id, err
}

func (t transaction) AttachTeacher(ctx context.Context, link admin.TeacherLink) error {
	const query = `
		UPDATE teachers
		SET
		    user_id = $2
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, link.TeacherID, link.UserID)
	return err
}

func (t transaction) DetachTeacher(ctx context.Context, id int64) error {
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
