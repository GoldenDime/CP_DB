package service

import (
	"context"
	"fmt"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

type IssueOrderParams struct {
	ActorID int64
	OrderID int64
}

// IssueOrder регистрирует выдачу сотрудником. Повтор не меняет дату выдачи и срок возврата.
func (s *Service) IssueOrder(ctx context.Context, p IssueOrderParams) (Result, error) {
	var result Result
	err := s.repo.Transact(ctx, p.ActorID, func(ctx context.Context, tx Tx) error {
		order, err := tx.LockOrder(ctx, p.OrderID)
		if err != nil {
			return err
		}
		if order.StudentID == p.ActorID {
			return model.ErrSelf
		}
		if order.Last().Status == model.Issued {
			result = Result{Order: order, Repeated: true}
			return nil
		}

		if order.Last().Status != model.Placed {
			return model.ErrStatus
		}

		err = tx.AddEvent(ctx, OrderEvent{
			OrderID: p.OrderID, ActorID: p.ActorID,
			Event: model.Event{Status: model.Issued, Revision: order.Last().Revision + 1, At: s.now()},
		})
		if err != nil {
			return err
		}

		// Срок П-3 вычисляется в запросе по записанному времени выдачи.
		issued, err := tx.Order(ctx, p.OrderID)
		result = Result{Order: issued}
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("issue order: %w", err)
	}

	return result, nil
}
