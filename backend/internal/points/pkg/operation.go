// Package points contains the data and errors shared by posting participants.
package points

import "errors"

var (
	ErrConflict = errors.New("idempotency_conflict")
	ErrSelf     = errors.New("self_award")
	ErrInvalid  = errors.New("invalid_operation")
)

type Operation struct {
	ID, StudentID, ActorID, AttendanceID, OrderID, OriginalID, Amount int64
	Type, Key                                                         string
}

func (o Operation) SameBusinessParameters(p Operation) bool {
	return o.Type == p.Type && o.StudentID == p.StudentID && o.OrderID == p.OrderID && o.AttendanceID == p.AttendanceID && o.OriginalID == p.OriginalID && o.Amount == p.Amount
}
