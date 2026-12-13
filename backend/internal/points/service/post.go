// Package service validates business sources before posting a movement.
package service

import (
	"context"

	p "github.com/goldendime/it_project/backend/internal/points/pkg"
)

type Repository interface {
	Find(context.Context, int64, string) (*p.Operation, error)
	CanAwardAttendance(context.Context, p.Operation) (bool, error)
	MatchesPurchase(context.Context, p.Operation) (bool, error)
	MatchesUncompensatedOriginal(context.Context, p.Operation, string) (bool, error)
	Insert(context.Context, p.Operation) (int64, error)
}

func Post(ctx context.Context, r Repository, op p.Operation) (int64, error) {
	if op.ActorID <= 0 || op.StudentID <= 0 || op.Amount == 0 || op.Key == "" {
		return 0, p.ErrInvalid
	}
	if op.Type == "attendance_award" && op.StudentID == op.ActorID {
		return 0, p.ErrSelf
	}
	previous, err := r.Find(ctx, op.ActorID, op.Key)
	if err != nil {
		return 0, err
	}
	if previous != nil {
		if !op.SameBusinessParameters(*previous) {
			return 0, p.ErrConflict
		}
		return previous.ID, nil
	}
	var ok bool
	switch op.Type {
	case "attendance_award":
		if op.Amount <= 0 || op.OriginalID != 0 || op.OrderID != 0 {
			return 0, p.ErrInvalid
		}
		ok, err = r.CanAwardAttendance(ctx, op)
	case "order_purchase":
		if op.Amount >= 0 || op.OriginalID != 0 || op.AttendanceID != 0 {
			return 0, p.ErrInvalid
		}
		ok, err = r.MatchesPurchase(ctx, op)
	case "attendance_reversal":
		ok, err = r.MatchesUncompensatedOriginal(ctx, op, "attendance_award")
	case "order_cancel", "order_refund":
		ok, err = r.MatchesUncompensatedOriginal(ctx, op, "order_purchase")
	default:
		return 0, p.ErrInvalid
	}
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, p.ErrInvalid
	}
	return r.Insert(ctx, op)
}
