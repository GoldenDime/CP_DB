package points

import (
	"errors"
	"time"
)

var (
	ErrValidation = errors.New("validation_error")
	ErrBusy       = errors.New("busy_retry")
	ErrTimeout    = errors.New("db_timeout")
)

// Balance разделяет фактический остаток, доступную сумму и задолженность.
type Balance struct {
	Balance   int64      `json:"balance,string"`
	Available int64      `json:"available,string"`
	Debt      int64      `json:"debt,string"`
	Updated   time.Time  `json:"updated_at"`
	Checked   *time.Time `json:"checked_at"`
}

// GetMovementsParams задаёт страницу истории и включительные даты по Москве.
// Нулевая дата снимает ограничение с соответствующего конца периода.
type GetMovementsParams struct {
	StudentID int64
	From      time.Time
	To        time.Time
	Kind      string
	Page      int
	Size      int
}

// Movement содержит сумму проведённой операции и ссылки на связанное исправление.
type Movement struct {
	ID           int64         `json:"operation_id,string"`
	Type         OperationType `json:"type"`
	Amount       int64         `json:"amount,string"`
	Created      time.Time     `json:"created_at"`
	Attendance   *int64        `json:"attendance_id,string"`
	Order        *int64        `json:"order_id,string"`
	Original     *int64        `json:"original_operation_id,string"`
	Compensation *int64        `json:"compensation_operation_id,string"`
	Description  string        `json:"description"`
	Reason       *string       `json:"compensation_reason"`
}

type Movements struct {
	Items []Movement `json:"items"`
	Total int64      `json:"total"`
	Page  int        `json:"page"`
	Size  int        `json:"page_size"`
}
