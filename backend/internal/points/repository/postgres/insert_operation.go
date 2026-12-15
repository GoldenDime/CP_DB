package postgres

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
)

// InsertOperation записывает основание и движение в транзакции вызывающего
// сценария. Для движения берём только ID, полученный в этом же вызове.
func (r transaction) InsertOperation(ctx context.Context, p points.CreateOperationParams) (int64, error) {
	const query = `
		INSERT INTO operations (
			type,
			student_id,
			attendance_id,
			order_id,
			user_id,
			idempotency_key,
			original_operation_id
		)
		VALUES (
			$1,
			$2,
			NULLIF($3::bigint, 0),
			NULLIF($4::bigint, 0),
			$5,
			$6::uuid,
			NULLIF($7::bigint, 0)
		)
		RETURNING id
	`
	var id int64
	err := r.tx.QueryRow(ctx, query,
		p.Type, p.StudentID, p.AttendanceID, p.OrderID, p.ActorID, p.Key, p.OriginalID,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert operation: %w", err)
	}

	// Триггер ledger_apply изменит баланс в этой же транзакции.
	const insertLedger = `
		INSERT INTO ledger (operation_id, student_id, amount)
		VALUES ($1, $2, $3)
	`

	if _, err := r.tx.Exec(ctx, insertLedger, id, p.StudentID, p.Amount); err != nil {
		return 0, fmt.Errorf("insert ledger entry: %w", err)
	}

	return id, nil
}
