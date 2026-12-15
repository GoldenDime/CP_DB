package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/database"
)

// NextStudents продолжает обход с последнего проверенного ID без растущего OFFSET.
func (r *Repository) NextStudents(ctx context.Context, after int64, limit int) ([]int64, error) {
	const query = `
		SELECT student_id
		FROM balances
		WHERE student_id > $1
		ORDER BY student_id
		LIMIT $2
	`
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	rows, err := r.pool.Query(ctx, query, after, limit)
	if err != nil {
		return nil, err
	}

	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// CheckBalance сверяет счёт в READ COMMITTED. Возвращает true только после
// успешной фиксации исправления. Обычная проверка меняет только checked_at.
func (r *Repository) CheckBalance(ctx context.Context, studentID int64) (bool, error) {
	var mismatch bool
	opts := database.Options{Reason: "reconcile", Retry: true}

	err := database.Within(ctx, r.pool, opts, func(ctx context.Context, tx pgx.Tx) error {
		balance, err := (transaction{tx: tx}).LockBalance(ctx, studentID)
		if err != nil {
			return fmt.Errorf("lock balance: %w", err)
		}

		// Во время ожидания блокировки могла завершиться покупка. Отдельный
		// запрос получает свежий снимок, в котором уже есть её движение.
		const query = `
			SELECT COALESCE(SUM(amount), 0)::bigint
			FROM ledger
			WHERE student_id = $1
		`
		var total int64

		if err := tx.QueryRow(ctx, query, studentID).Scan(&total); err != nil {
			return fmt.Errorf("sum ledger: %w", err)
		}

		mismatch = balance != total
		if mismatch {
			const repair = `
				UPDATE balances
				SET
					value = $2,
					updated_at = clock_timestamp(),
					checked_at = clock_timestamp()
				WHERE student_id = $1
			`
			_, err := tx.Exec(ctx, repair, studentID, total)
			return err
		}

		const checked = `
			UPDATE balances
			SET checked_at = clock_timestamp()
			WHERE student_id = $1
		`
		_, err = tx.Exec(ctx, checked, studentID)
		return err
	})
	if err != nil {
		return false, err
	}

	return mismatch, nil
}
