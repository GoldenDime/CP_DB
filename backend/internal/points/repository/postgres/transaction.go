// Package postgres хранит операции и движения баллов в PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/points/model"
	"github.com/goldendime/it_project/backend/internal/points/service"
)

// У транзакционного репозитория нет доступа к пулу. Все блокировки и записи
// принадлежат той же транзакции, что отметка либо заказ.
type transaction struct {
	tx pgx.Tx
}

// NewWriter подключает проведение баллов к открытой транзакции.
func NewWriter(tx pgx.Tx) *service.Writer {
	return service.NewWriter(transaction{tx: tx})
}

// LockKey защищает от параллельного создания операции, пока её строки ещё нет.
func (r transaction) LockKey(ctx context.Context, actorID int64, key string) error {
	const query = `
		SELECT pg_advisory_xact_lock(hashtextextended($1, 0))
	`
	_, err := r.tx.Exec(ctx, query, fmt.Sprintf("%d:%s", actorID, strings.ToLower(key)))
	return err
}

// LockBalance читает актуальное значение после ожидания предыдущей покупки.
func (r transaction) LockBalance(ctx context.Context, studentID int64) (int64, error) {
	const query = `
		SELECT value
		FROM balances
		WHERE student_id = $1
		FOR UPDATE
	`
	var balance int64
	err := r.tx.QueryRow(ctx, query, studentID).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, points.ErrMissing
	}

	return balance, err
}

// LockBalances берёт блокировки в одном порядке для всех ведомостей, даже
// если преподаватели отправили списки одних студентов в разном порядке.
func (r transaction) LockBalances(ctx context.Context, studentIDs []int64) error {
	const query = `
		SELECT student_id
		FROM balances
		WHERE student_id = ANY ($1::bigint[])
		ORDER BY student_id
		FOR UPDATE
	`
	tag, err := r.tx.Exec(ctx, query, studentIDs)
	if err != nil {
		return err
	}

	if tag.RowsAffected() != int64(len(studentIDs)) {
		return points.ErrMissing
	}

	return nil
}

// GetOperation возвращает исходную сумму из журнала, независимо от текущей
// цены товара или ставки начисления.
func (r transaction) GetOperation(ctx context.Context, actorID int64, key string) (*points.Operation, error) {
	const query = `
		SELECT
			o.id,
			o.type::text,
			o.student_id,
			o.user_id,
			COALESCE(o.attendance_id, 0),
			COALESCE(o.order_id, 0),
			COALESCE(o.original_operation_id, 0),
			o.idempotency_key::text,
			(
				SELECT SUM(l.amount)::bigint
				FROM ledger l
				WHERE l.operation_id = o.id
			)
		FROM operations o
		WHERE o.user_id = $1
			AND o.idempotency_key = $2::uuid
	`
	var op points.Operation
	err := r.tx.QueryRow(ctx, query, actorID, key).Scan(
		&op.ID, &op.Type, &op.StudentID, &op.ActorID, &op.AttendanceID,
		&op.OrderID, &op.OriginalID, &op.Key, &op.Amount,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &op, nil
}
