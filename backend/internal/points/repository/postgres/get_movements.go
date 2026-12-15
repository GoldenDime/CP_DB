package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/database"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

// Обе даты включены. Верхнюю границу переносим на начало следующего дня,
// чтобы не потерять движения с дробной секундой перед полуночью.
const historyFilter = `
			FROM operations o
			WHERE o.student_id = $1
				AND ($2::date IS NULL OR o.created_at >= ($2::date::timestamp AT TIME ZONE 'Europe/Moscow'))
				AND ($3::date IS NULL OR o.created_at < (($3::date + 1)::timestamp AT TIME ZONE 'Europe/Moscow'))
				AND (
					$4::text = 'all'
					OR ($4 = 'attendance' AND o.attendance_id IS NOT NULL)
					OR ($4 = 'purchase' AND o.order_id IS NOT NULL)
				)
`

func optionalDate(date time.Time) any {
	if date.IsZero() {
		return nil
	}
	return date.Format(time.DateOnly)
}

// GetMovements считает записи и загружает страницу в одном снимке REPEATABLE READ.
// Иначе новая покупка между запросами могла бы сдвинуть границу страницы.
func (r *Repository) GetMovements(ctx context.Context, p points.GetMovementsParams) (points.Movements, error) {
	result := points.Movements{Page: p.Page, Size: p.Size}
	args := []any{p.StudentID, optionalDate(p.From), optionalDate(p.To), p.Kind}
	opts := database.Options{ReadOnly: true}

	err := database.Within(ctx, r.pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		const count = `
			SELECT COUNT(*)` + historyFilter
		if err := tx.QueryRow(ctx, count, args...).Scan(&result.Total); err != nil {
			return fmt.Errorf("count operations: %w", err)
		}

		// Вначале отбираем страницу, чтобы формировать подписи только для неё.
		const query = `
			WITH page AS (
				SELECT
					o.id,
					o.type,
					o.created_at,
					o.attendance_id,
					o.order_id,
					o.original_operation_id` + historyFilter + `
				ORDER BY o.created_at DESC, o.id DESC
				LIMIT $5 OFFSET $6
			)
			SELECT
				o.id,
				o.type::text,
				(SELECT SUM(amount)::bigint FROM ledger WHERE operation_id = o.id),
				o.created_at,
				o.attendance_id,
				o.order_id,
				o.original_operation_id,
				c.id,
				CASE o.type
					WHEN 'attendance_award' THEN FORMAT('Посещение: %s, %s, %s-я пара', s.name, TO_CHAR(l.lesson_date, 'DD.MM'), l.slot_no)
					WHEN 'attendance_reversal' THEN FORMAT('Исправление отметки: %s, %s', s.name, TO_CHAR(l.lesson_date, 'DD.MM'))
					WHEN 'order_purchase' THEN FORMAT('Покупка: %s, код %s', p.name, ord.pickup_code)
					WHEN 'order_cancel' THEN FORMAT('Отмена заказа: %s, код %s', p.name, ord.pickup_code)
					WHEN 'order_refund' THEN FORMAT('Возврат: %s, код %s', p.name, ord.pickup_code)
				END,
				CASE c.type
					WHEN 'attendance_reversal' THEN 'отметка исправлена'
					WHEN 'order_cancel' THEN 'заказ отменён'
					WHEN 'order_refund' THEN 'товар возвращён'
				END
			FROM page o
			LEFT JOIN operations c ON c.original_operation_id = o.id
			LEFT JOIN attendances a ON a.id = o.attendance_id
			LEFT JOIN lessons l ON l.id = a.lesson_id
			LEFT JOIN subjects s ON s.id = l.subject_id
			LEFT JOIN orders ord ON ord.id = o.order_id
			LEFT JOIN products p ON p.id = ord.product_id
			ORDER BY o.created_at DESC, o.id DESC
		`
		offset := (p.Page - 1) * p.Size

		rows, err := tx.Query(ctx, query, append(args, p.Size, offset)...)
		if err != nil {
			return fmt.Errorf("query operations: %w", err)
		}

		result.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[points.Movement])
		return err
	})
	if err != nil {
		return points.Movements{}, readError(err)
	}

	return result, nil
}
