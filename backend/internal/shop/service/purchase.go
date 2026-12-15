package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

type PurchaseParams struct {
	StudentID     int64
	ProductID     int32
	ExpectedPrice int32
	Key           string
}

// Purchase оформляет заказ и списывает баллы и товар в одной транзакции.
// При повторе сверяем цену заказа, даже если в каталоге она уже изменилась.
func (s *Service) Purchase(ctx context.Context, p PurchaseParams) (Result, error) {
	if p.ProductID <= 0 || p.ExpectedPrice <= 0 || p.Key == "" {
		return Result{}, model.ErrValidation
	}

	var result Result
	err := s.repo.Transact(ctx, p.StudentID, func(ctx context.Context, tx Tx) error {
		old, err := lockOperation(ctx, tx.Points(), p.StudentID, p.Key)
		if err != nil {
			return err
		}
		if old != nil {
			if old.Type != points.OrderPurchase {
				return model.ErrConflict
			}

			order, err := tx.Order(ctx, old.OrderID)
			if err != nil {
				return err
			}
			if order.StudentID != p.StudentID || order.ProductID != p.ProductID || order.Price != p.ExpectedPrice {
				return model.ErrConflict
			}

			result = Result{Order: order, Operation: old.ID, Repeated: true}
			return nil
		}

		// Покупка и компенсации всегда блокируют сначала баланс, затем товар.
		balance, err := tx.Points().LockBalance(ctx, p.StudentID)
		if err != nil {
			return err
		}

		product, err := tx.LockProduct(ctx, p.ProductID)
		if err != nil {
			return err
		}

		if err := checkPurchase(product, p.ExpectedPrice, balance); err != nil {
			return err
		}

		now := s.now()
		id, err := tx.CreateOrder(ctx, p.StudentID, product, now)
		if err != nil {
			return fmt.Errorf("create order: %w", err)
		}

		err = tx.AddEvent(ctx, OrderEvent{
			OrderID: id, ActorID: p.StudentID,
			Event: model.Event{Status: model.Placed, Revision: 1, At: now},
		})
		if err != nil {
			return err
		}

		op, err := tx.Points().CreateOperation(ctx, points.CreateOperationParams{
			ActorID: p.StudentID, StudentID: p.StudentID, OrderID: id,
			Type: points.OrderPurchase, Key: p.Key, Amount: -int64(product.Price),
		})
		if err != nil {
			return err
		}

		product.Stock--
		if _, err := tx.UpdateProduct(ctx, product); err != nil {
			return err
		}

		order, err := tx.Order(ctx, id)
		result = Result{Order: order, Operation: op}
		return err
	})
	if err != nil {
		return Result{}, fmt.Errorf("purchase: %w", err)
	}

	return result, nil
}

func checkPurchase(product model.Product, expectedPrice int32, balance int64) error {
	switch {
	case product.Price != expectedPrice:
		return &model.PriceChanged{Expected: expectedPrice, Current: product.Price}
	case !product.OnSale:
		return model.ErrNotOnSale
	case product.Stock == 0:
		return model.ErrOutOfStock
	case balance < int64(product.Price):
		return model.ErrFunds
	}

	return nil
}

func lockOperation(ctx context.Context, writer Points, actorID int64, key string) (*points.Operation, error) {
	if err := writer.LockKey(ctx, actorID, key); err != nil {
		return nil, err
	}
	return writer.GetOperation(ctx, actorID, key)
}
