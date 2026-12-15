package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

// Showcase показывает только товары в продаже. Для покупки остаток баллов
// будет прочитан повторно под блокировкой.
func (s *Service) Showcase(ctx context.Context, studentID int64, page model.Page) ([]model.Product, int64, error) {
	balance, err := s.balances.GetBalance(ctx, studentID)
	if err != nil {
		return nil, 0, fmt.Errorf("showcase balance: %w", err)
	}

	items, err := s.repo.Products(ctx, model.Showcase, page)
	return items, balance.Balance, err
}

// Products возвращает сотруднику все товары, включая снятые с продажи.
func (s *Service) Products(ctx context.Context, page model.Page) ([]model.Product, error) {
	return s.repo.Products(ctx, model.AllProducts, page)
}

func validate(p model.Product) error {
	if strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > 100 ||
		utf8.RuneCountInString(p.Description) > 2000 || p.Price <= 0 || p.Stock < 0 {
		return model.ErrValidation
	}

	return nil
}

// CreateProduct проверяет карточку до загрузки фото и создаёт товар.
func (s *Service) CreateProduct(ctx context.Context, actor int64, p model.Product, photo []byte) (model.Product, error) {
	if err := validate(p); err != nil {
		return model.Product{}, err
	}

	p.Photo = model.DefaultPhoto
	if photo != nil {
		path, err := s.photos.Save(ctx, photo)
		if err != nil {
			return model.Product{}, fmt.Errorf("save product photo: %w", err)
		}

		p.Photo = path
	}

	var result model.Product
	err := s.repo.Transact(ctx, actor, func(ctx context.Context, tx Tx) error {
		created, err := tx.CreateProduct(ctx, p)
		result = created
		return err
	})
	if err != nil {
		return model.Product{}, fmt.Errorf("create product: %w", err)
	}

	return result, nil
}

type UpdateProductParams struct {
	ActorID   int64
	ProductID int32
	Patch     model.Patch
	Photo     []byte
}

// UpdateProduct сверяет ожидаемый остаток под блокировкой товара.
func (s *Service) UpdateProduct(ctx context.Context, p UpdateProductParams) (model.Product, error) {
	// Повтор транзакции после взаимной блокировки не должен повторять загрузку в S3.
	var path string
	if p.Photo != nil {
		var err error
		path, err = s.photos.Save(ctx, p.Photo)
		if err != nil {
			return model.Product{}, fmt.Errorf("replace product photo: %w", err)
		}
	}

	var result model.Product
	err := s.repo.Transact(ctx, p.ActorID, func(ctx context.Context, tx Tx) error {
		product, err := tx.LockProduct(ctx, p.ProductID)
		if err != nil {
			return err
		}

		if err := applyPatch(&product, p.Patch); err != nil {
			return err
		}
		if path != "" {
			product.Photo = path
		}

		result, err = tx.UpdateProduct(ctx, product)
		return err
	})
	if err != nil {
		return model.Product{}, fmt.Errorf("update product: %w", err)
	}

	return result, nil
}

func applyPatch(product *model.Product, patch model.Patch) error {
	if patch.Stock != nil {
		if patch.ExpectedStock == nil {
			return model.ErrValidation
		}
		if product.Stock != *patch.ExpectedStock {
			return &model.StockConflict{Current: product.Stock}
		}

		product.Stock = *patch.Stock
	}

	if patch.Name != nil {
		product.Name = *patch.Name
	}
	if patch.Description != nil {
		product.Description = *patch.Description
	}
	if patch.Price != nil {
		product.Price = *patch.Price
	}
	if patch.OnSale != nil {
		product.OnSale = *patch.OnSale
	}

	return validate(*product)
}
