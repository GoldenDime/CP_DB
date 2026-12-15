package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/points/model"
)

// GetAttendanceSource читает отметку и наличие начисления без отмены.
// Прежние пары начисление–отмена не препятствуют новому начислению.
func (r transaction) GetAttendanceSource(ctx context.Context, attendanceID int64) (*points.AttendanceSource, error) {
	const query = `
		SELECT
			a.student_id,
			COALESCE(t.user_id, 0),
			a.status::text,
			EXISTS (
				SELECT 1
				FROM operations award
				LEFT JOIN operations reversal ON reversal.original_operation_id = award.id
				WHERE award.attendance_id = a.id
					AND award.type = 'attendance_award'
					AND reversal.id IS NULL
			)
		FROM attendances a
		JOIN lessons l ON l.id = a.lesson_id
		JOIN teachers t ON t.id = l.teacher_id
		WHERE a.id = $1
	`
	var mark points.AttendanceSource
	err := r.tx.QueryRow(ctx, query, attendanceID).Scan(
		&mark.StudentID, &mark.TeacherID, &mark.Status, &mark.HasActiveAward,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &mark, nil
}

// GetPurchaseSource возвращает владельца и зафиксированную в заказе цену.
func (r transaction) GetPurchaseSource(ctx context.Context, orderID int64) (*points.PurchaseSource, error) {
	const query = `
		SELECT student_id, purchase_price
		FROM orders
		WHERE id = $1
	`
	var purchase points.PurchaseSource
	err := r.tx.QueryRow(ctx, query, orderID).Scan(&purchase.StudentID, &purchase.Price)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &purchase, nil
}

// GetOriginalOperation читает основание, проведённую сумму и признак отмены
// одним запросом в транзакции ведомости или заказа.
func (r transaction) GetOriginalOperation(ctx context.Context, operationID int64) (*points.OriginalOperation, error) {
	const query = `
		SELECT
			o.type::text,
			o.student_id,
			COALESCE(o.attendance_id, 0),
			COALESCE(o.order_id, 0),
			(
				SELECT COALESCE(SUM(l.amount), 0)::bigint
				FROM ledger l
				WHERE l.operation_id = o.id
			),
			c.id IS NOT NULL
		FROM operations o
		LEFT JOIN operations c ON c.original_operation_id = o.id
		WHERE o.id = $1
	`
	var original points.OriginalOperation
	err := r.tx.QueryRow(ctx, query, operationID).Scan(
		&original.Type, &original.StudentID, &original.AttendanceID,
		&original.OrderID, &original.Amount, &original.Compensated,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &original, nil
}
