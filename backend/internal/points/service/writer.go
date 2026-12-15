// Package service реализует проведение, чтение и сверку баллов.
package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
)

// OperationRepository работает в транзакции ведомости или заказа.
type OperationRepository interface {
	// LockKey ставит запросы одного исполнителя с одинаковым ключом в очередь до завершения транзакции.
	LockKey(ctx context.Context, actorID int64, key string) error

	// LockBalance блокирует строку баланса и возвращает актуальную сумму после ожидания других операций.
	LockBalance(ctx context.Context, studentID int64) (int64, error)

	// LockBalances блокирует балансы по возрастанию ID студентов, чтобы избежать взаимных блокировок.
	LockBalances(ctx context.Context, studentIDs []int64) error

	// GetOperation ищет операцию по исполнителю и ключу повтора. Возвращает nil, если ключ ещё не
	// использован.
	GetOperation(ctx context.Context, actorID int64, key string) (*points.Operation, error)

	// GetAttendanceSource возвращает данные отметки и признак действующего начисления за неё.
	GetAttendanceSource(ctx context.Context, attendanceID int64) (*points.AttendanceSource, error)

	// GetPurchaseSource возвращает покупателя и цену на момент оформления заказа для проверки списания.
	GetPurchaseSource(ctx context.Context, orderID int64) (*points.PurchaseSource, error)

	// GetOriginalOperation загружает исходную операцию и её сумму для проверки компенсации.
	GetOriginalOperation(ctx context.Context, operationID int64) (*points.OriginalOperation, error)

	// InsertOperation записывает операцию и движение баллов в текущей транзакции и возвращает ID
	// операции.
	InsertOperation(context.Context, points.CreateOperationParams) (int64, error)
}

// Writer не открывает транзакцию. За фиксацию операции вместе с её основанием
// отвечает вызвавший сценарий, даже когда в ведомости несколько начислений.
type Writer struct {
	repository OperationRepository
}

// NewWriter связывает операции с одной транзакцией.
func NewWriter(repository OperationRepository) *Writer {
	return &Writer{repository: repository}
}

// LockKey сериализует запросы одного пользователя с одинаковым ключом.
// Для ведомости вызывающий код заранее сортирует ключи во избежание взаимной блокировки.
func (w *Writer) LockKey(ctx context.Context, actorID int64, key string) error {
	if err := w.repository.LockKey(ctx, actorID, key); err != nil {
		return fmt.Errorf("lock operation key: %w", err)
	}
	return nil
}

// LockBalance возвращает остаток под блокировкой для проверки суммы покупки.
func (w *Writer) LockBalance(ctx context.Context, studentID int64) (int64, error) {
	balance, err := w.repository.LockBalance(ctx, studentID)
	if err != nil {
		return 0, fmt.Errorf("lock balance: %w", err)
	}

	return balance, nil
}

// LockBalances блокирует все балансы ведомости. Отсутствие хотя бы одного
// баланса прерывает сдачу до изменения первой отметки.
func (w *Writer) LockBalances(ctx context.Context, studentIDs []int64) error {
	if err := w.repository.LockBalances(ctx, studentIDs); err != nil {
		return fmt.Errorf("lock attendance balances: %w", err)
	}
	return nil
}

// GetOperation возвращает nil для нового ключа. Повтор покупки или ведомости
// вызывающий сценарий проверяет до изменения заказа или отметок.
func (w *Writer) GetOperation(ctx context.Context, actorID int64, key string) (*points.Operation, error) {
	op, err := w.repository.GetOperation(ctx, actorID, key)
	if err != nil {
		return nil, fmt.Errorf("get operation by key: %w", err)
	}

	return op, nil
}
