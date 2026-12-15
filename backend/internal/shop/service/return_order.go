package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

// ReturnOrder принимает выданный товар до конца срока П-3 включительно.
func (s *Service) ReturnOrder(ctx context.Context, p CompensationParams) (Result, error) {
	var result Result
	err := s.repo.Transact(ctx, p.ActorID, func(ctx context.Context, tx Tx) error {
		order, old, err := lockCompensation(ctx, tx, p)
		if err != nil {
			return err
		}
		if order.StudentID == p.ActorID {
			return model.ErrSelf
		}
		if old != nil {
			result, err = repeatCompensation(order, old, points.OrderRefund)
			return err
		}

		if order.Last().Status != model.Issued {
			return model.ErrStatus
		}

		now := s.now()
		if !withinReturnPeriod(order, now) {
			return model.ErrExpired
		}

		result, err = compensate(ctx, tx, p, order, points.OrderRefund, now)
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("return order: %w", err)
	}

	return result, nil
}
