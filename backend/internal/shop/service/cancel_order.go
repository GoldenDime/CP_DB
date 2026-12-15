package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

// CancelOrder отменяет ещё не выданный заказ по запросу его владельца.
func (s *Service) CancelOrder(ctx context.Context, p CompensationParams) (Result, error) {
	var result Result
	err := s.repo.Transact(ctx, p.ActorID, func(ctx context.Context, tx Tx) error {
		order, old, err := lockCompensation(ctx, tx, p)
		if err != nil {
			return err
		}
		if order.StudentID != p.ActorID {
			return model.ErrMissing
		}
		if old != nil {
			result, err = repeatCompensation(order, old, points.OrderCancel)
			return err
		}

		if order.Last().Status != model.Placed {
			return model.ErrStatus
		}

		now := s.now()

		result, err = compensate(ctx, tx, p, order, points.OrderCancel, now)
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("cancel order: %w", err)
	}

	return result, nil
}
