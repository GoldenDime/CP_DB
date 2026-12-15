// Package points описывает операции с баллами и состояние счёта студента.
package points

import "errors"

var (
	ErrSelf     = errors.New("self_award")
	ErrConflict = errors.New("idempotency_conflict")
	ErrInvalid  = errors.New("invalid_operation")
	ErrMissing  = errors.New("balance not found")
)

type OperationType string

const (
	AttendanceAward    OperationType = "attendance_award"
	AttendanceReversal OperationType = "attendance_reversal"
	OrderPurchase      OperationType = "order_purchase"
	OrderCancel        OperationType = "order_cancel"
	OrderRefund        OperationType = "order_refund"
)

// CreateOperationParams задаёт одно движение. Нулевой ID означает отсутствие ссылки.
// ID самой операции выдаёт БД, поэтому добавить движение к старой операции нельзя.
type CreateOperationParams struct {
	ActorID      int64
	StudentID    int64
	Type         OperationType
	Amount       int64
	Key          string
	AttendanceID int64
	OrderID      int64
	OriginalID   int64
}

// Operation хранит условия уже проведённой операции для проверки повтора.
type Operation struct {
	ID           int64
	ActorID      int64
	StudentID    int64
	Type         OperationType
	Amount       int64
	Key          string
	AttendanceID int64
	OrderID      int64
	OriginalID   int64
}

// Matches сравнивает параметры после поиска по исполнителю и ключу запроса.
func (o Operation) Matches(p CreateOperationParams) bool {
	return o.Type == p.Type && o.StudentID == p.StudentID && o.Amount == p.Amount &&
		o.AttendanceID == p.AttendanceID && o.OrderID == p.OrderID && o.OriginalID == p.OriginalID
}
