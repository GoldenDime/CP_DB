package postgres

import (
	"context"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

func (t transaction) LockRoster(ctx context.Context) error {
	const query = `
		SELECT
		    pg_advisory_xact_lock(hashtext('attendance_roster'))
	`
	_, err := t.Exec(ctx, query)
	return err
}

func (t transaction) MoveStudent(ctx context.Context, transfer admin.StudentTransfer) error {
	const query = `
		UPDATE students
		SET
		    group_id = $2
		WHERE id = $1
	`
	tag, err := t.Exec(ctx, query, transfer.StudentID, transfer.GroupID)
	if err == nil && tag.RowsAffected() == 0 {
		return admin.ErrMissing
	}

	return err
}

func (t transaction) LockGroup(ctx context.Context, id int) (admin.GroupState, error) {
	var g admin.GroupState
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

func (t transaction) RenameGroup(ctx context.Context, id int, next admin.GroupState) error {
	const query = `
		UPDATE groups
		SET
		    number = $2,
		    course = $3
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, next.Number, next.Course)
	return err
}
