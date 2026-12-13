package postgres

import (
	"context"
	"errors"
	"fmt"
	p "github.com/goldendime/it_project/backend/internal/points/pkg"
	"github.com/jackc/pgx/v5"
)

type Repository struct{ Tx pgx.Tx }

func (r Repository) LockKey(ctx context.Context, actor int64, key string) error {
	const query = `
		SELECT
		    pg_advisory_xact_lock(hashtextextended($1, 0))
	`
	_, err := r.Tx.Exec(ctx, query, fmt.Sprintf("%d:%s", actor, key))
	return err
}

func (r Repository) Find(ctx context.Context, actor int64, key string) (*p.Operation, error) {
	var op p.Operation
	const query = `
		SELECT
		    o.id,
		    o.type::text,
		    o.student_id,
		    o.user_id,
		    coalesce(o.attendance_id, 0),
		    coalesce(o.order_id, 0),
		    coalesce(o.original_operation_id, 0),
		    o.idempotency_key::text,
		(
		        SELECT
		            SUM(l.amount)::bigint
		        FROM ledger l
		        WHERE l.operation_id = o.id)
		FROM operations o
		WHERE o.user_id = $1
		    AND o.idempotency_key = $2::uuid
	`
	err := r.Tx.QueryRow(ctx, query, actor, key).Scan(
		&op.ID, &op.Type, &op.StudentID, &op.ActorID, &op.AttendanceID, &op.OrderID, &op.OriginalID, &op.Key, &op.Amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &op, nil
}

func (r Repository) CanAwardAttendance(ctx context.Context, op p.Operation) (bool, error) {
	var valid bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM attendances a
		            JOIN lessons le ON le.id = a.lesson_id
		            JOIN teachers t ON t.id = le.teacher_id
		        WHERE a.id = $1
		            AND a.student_id = $2
		            AND a.status = 'present'
		            AND t.user_id IS DISTINCT FROM a.student_id
		            AND NOT EXISTS (
		                SELECT
		                FROM operations o
		                WHERE o.attendance_id = a.id
		                    AND o.type = 'attendance_award'
		                    AND NOT EXISTS (
		                        SELECT
		                        FROM operations c
		                        WHERE c.original_operation_id = o.id)))
	`
	err := r.Tx.QueryRow(ctx, query, op.AttendanceID, op.StudentID).Scan(&valid)
	return valid, err
}

func (r Repository) MatchesPurchase(ctx context.Context, op p.Operation) (bool, error) {
	var valid bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM orders o
		        WHERE o.id = $1
		            AND o.student_id = $2
		            AND o.purchase_price::bigint = - $3::bigint)
	`
	err := r.Tx.QueryRow(ctx, query, op.OrderID, op.StudentID, op.Amount).Scan(&valid)
	return valid, err
}

func (r Repository) MatchesUncompensatedOriginal(ctx context.Context, op p.Operation, originalType string) (bool, error) {
	var valid bool
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM operations o
		        WHERE o.id = $1
		            AND o.type = $2::operation_type
		            AND o.student_id = $3
		            AND coalesce(o.order_id, 0) = $4
		            AND coalesce(o.attendance_id, 0) = $5
		            AND (
		                SELECT
		                    sum(l.amount)
		                FROM ledger l
		                WHERE l.operation_id = o.id) = - $6::numeric
		                AND NOT EXISTS (
		                    SELECT
		                    FROM operations c
		                    WHERE c.original_operation_id = o.id))
	`
	err := r.Tx.QueryRow(ctx, query,
		op.OriginalID, originalType, op.StudentID, op.OrderID, op.AttendanceID, op.Amount).Scan(&valid)
	return valid, err
}
func (r Repository) Insert(ctx context.Context, op p.Operation) (int64, error) {
	var id int64
	const query = `
		INSERT INTO operations(type, student_id, attendance_id, order_id, user_id, idempotency_key, original_operation_id)
		    VALUES ($1, $2, nullif($3::bigint, 0), nullif($4::bigint, 0), $5, $6::uuid, nullif($7::bigint, 0))
		RETURNING id
	`
	err := r.Tx.QueryRow(ctx, query,
		op.Type, op.StudentID, op.AttendanceID, op.OrderID, op.ActorID, op.Key, op.OriginalID).Scan(&id)
	if err != nil {
		return 0, err
	}
	const insertLedgerQuery = `
		INSERT INTO ledger(operation_id, student_id, amount)
		    VALUES ($1, $2, $3)
	`
	_, err = r.Tx.Exec(ctx, insertLedgerQuery, id, op.StudentID, op.Amount)
	return id, err
}
