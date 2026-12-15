package service

import (
	"context"
	"github.com/goldendime/it_project/backend/internal/points/model"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"time"
)

type CompensationParams struct {
	ActorID int64
	OrderID int64
	Key     string
}

// Порядок блокировок одинаков для отмены и возврата. Право на заказ проверяем
// до сообщения о конфликте ключа, чтобы не раскрыть существование чужого заказа.
func lockCompensation(ctx context.Context, tx Tx, p CompensationParams) (model.Order, *points.Operation, error) {
	if p.Key == "" {
		return model.Order{}, nil, model.ErrValidation
	}

	old, err := lockOperation(ctx, tx.Points(), p.ActorID, p.Key)
	if err != nil {
		return model.Order{}, nil, err
	}

	order, err := tx.LockOrder(ctx, p.OrderID)
	return order, old, err
}

func repeatCompensation(order model.Order, old *points.Operation, kind points.OperationType) (Result, error) {
	if old.Type != kind || old.OrderID != order.ID {
		return Result{}, model.ErrConflict
	}
	return Result{Order: order, Operation: old.ID, Repeated: true}, nil
}

func compensate(ctx context.Context, tx Tx, p CompensationParams, order model.Order, kind points.OperationType, at time.Time) (Result, error) {
	if _, err := tx.Points().LockBalance(ctx, order.StudentID); err != nil {
		return Result{}, err
	}

	product, err := tx.LockProduct(ctx, order.ProductID)
	if err != nil {
		return Result{}, err
	}

	// Возвращаем ровно сумму исходного списания, независимо от нынешней цены.
	op, err := tx.Points().CreateOperation(ctx, points.CreateOperationParams{
		ActorID: p.ActorID, StudentID: order.StudentID, OrderID: order.ID,
		OriginalID: order.PurchaseOperation, Amount: int64(order.Price), Key: p.Key, Type: kind,
	})
	if err != nil {
		return Result{}, err
	}

	product.Stock++
	if _, err := tx.UpdateProduct(ctx, product); err != nil {
		return Result{}, err
	}

	status := model.Cancelled
	if kind == points.OrderRefund {
		status = model.Returned
	}

	err = tx.AddEvent(ctx, OrderEvent{
		OrderID: order.ID, ActorID: p.ActorID,
		Event: model.Event{Status: status, Revision: order.Last().Revision + 1, At: at},
	})
	if err != nil {
		return Result{}, err
	}

	updated, err := tx.Order(ctx, order.ID)
	return Result{Order: updated, Operation: op}, err
}
