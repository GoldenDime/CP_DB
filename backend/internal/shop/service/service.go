package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	model "github.com/goldendime/it_project/backend/internal/shop/pkg"
)

// Repository binds every write in a business action to the same transaction.
type Repository interface {
	Transact(context.Context, int64, func(Repository) error) error
	LockKey(context.Context, int64, string) error
	Movement(context.Context, int64, string) (*model.Movement, error)
	Post(context.Context, model.Movement) (int64, error)
	Balance(context.Context, int64, bool) (int64, error)
	Product(context.Context, int32) (model.Product, error)
	CreateProduct(context.Context, model.Product) (model.Product, error)
	UpdateProduct(context.Context, model.Product) (model.Product, error)
	Products(context.Context, bool, model.Page) ([]model.Product, error)
	CreateOrder(context.Context, int64, model.Product, time.Time) (int64, error)
	LockOrder(context.Context, int64) error
	Order(context.Context, int64) (model.Order, error)
	OrderByCode(context.Context, string) (model.Order, error)
	Orders(context.Context, int64, string, model.Page) ([]model.Order, error)
	AddEvent(context.Context, int64, int64, model.Event) error
}

type Photos interface {
	Save(context.Context, []byte) (string, error)
}
type Service struct {
	repo   Repository
	photos Photos
	now    func() time.Time
}

func New(repo Repository, photos Photos, now func() time.Time) *Service {
	return &Service{repo: repo, photos: photos, now: now}
}

func (s *Service) Products(ctx context.Context, user int64, showcase bool, page model.Page) ([]model.Product, int64, error) {
	var balance int64
	var err error
	if showcase {
		balance, err = s.repo.Balance(ctx, user, false)
		if err != nil {
			return nil, 0, err
		}
	}
	products, err := s.repo.Products(ctx, showcase, page)
	return products, balance, err
}

func validate(p model.Product) error {
	if strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > 100 || utf8.RuneCountInString(p.Description) > 2000 || p.Price <= 0 || p.Stock < 0 {
		return model.ErrValidation
	}
	return nil
}
func (s *Service) CreateProduct(ctx context.Context, actor int64, p model.Product, photo []byte) (model.Product, error) {
	if err := validate(p); err != nil {
		return p, err
	}
	p.Photo = "no-photo.png"
	if photo != nil {
		path, err := s.photos.Save(ctx, photo)
		if err != nil {
			return p, err
		}
		p.Photo = path
	}
	err := s.repo.Transact(ctx, actor, func(tx Repository) error {
		created, err := tx.CreateProduct(ctx, p)
		if err == nil {
			p = created
		}
		return err
	})
	return p, err
}
func (s *Service) UpdateProduct(ctx context.Context, actor int64, id int32, patch model.Patch, photo []byte) (model.Product, error) {
	var result model.Product
	var path string
	if photo != nil {
		var err error
		path, err = s.photos.Save(ctx, photo)
		if err != nil {
			return result, err
		}
	}
	err := s.repo.Transact(ctx, actor, func(tx Repository) error {
		p, err := tx.Product(ctx, id)
		if err != nil {
			return err
		}
		if patch.Stock != nil {
			if patch.ExpectedStock == nil {
				return model.ErrValidation
			}
			if p.Stock != *patch.ExpectedStock {
				return &model.Conflict{Code: "stock_conflict", Details: map[string]any{"current_stock": p.Stock}}
			}
			p.Stock = *patch.Stock
		}
		if patch.Name != nil {
			p.Name = *patch.Name
		}
		if patch.Description != nil {
			p.Description = *patch.Description
		}
		if patch.Price != nil {
			p.Price = *patch.Price
		}
		if patch.OnSale != nil {
			p.OnSale = *patch.OnSale
		}
		if path != "" {
			p.Photo = path
		}
		if err := validate(p); err != nil {
			return err
		}
		result, err = tx.UpdateProduct(ctx, p)
		return err
	})
	return result, err
}

type Result struct {
	Order     model.Order
	Operation int64
	Repeated  bool
}

func (s *Service) Purchase(ctx context.Context, student int64, productID, expectedPrice int32, key string) (Result, error) {
	var result Result
	if productID <= 0 || expectedPrice <= 0 {
		return result, model.ErrValidation
	}
	err := s.repo.Transact(ctx, student, func(tx Repository) error {
		if err := tx.LockKey(ctx, student, key); err != nil {
			return err
		}
		old, err := tx.Movement(ctx, student, key)
		if err != nil {
			return err
		}
		if old != nil {
			if old.Kind != "order_purchase" {
				return conflict("idempotency_conflict")
			}
			order, err := tx.Order(ctx, old.Order)
			if err != nil {
				return err
			}
			if order.ProductID != productID || order.Price != expectedPrice {
				return conflict("idempotency_conflict")
			}
			result = Result{order, old.ID, true}
			return nil
		}
		balance, err := tx.Balance(ctx, student, true)
		if err != nil {
			return err
		}
		p, err := tx.Product(ctx, productID)
		if err != nil {
			return err
		}
		if p.Price != expectedPrice {
			return &model.Conflict{Code: "price_changed", Details: map[string]any{"expected_price": fmt.Sprint(expectedPrice), "current_price": fmt.Sprint(p.Price)}}
		}
		if !p.OnSale {
			return conflict("product_not_on_sale")
		}
		if p.Stock == 0 {
			return conflict("out_of_stock")
		}
		if balance < int64(p.Price) {
			return conflict("insufficient_points")
		}
		now := s.now()
		id, err := tx.CreateOrder(ctx, student, p, now)
		if err != nil {
			return err
		}
		if err := tx.AddEvent(ctx, id, student, model.Event{Status: "placed", Revision: 1, At: now}); err != nil {
			return err
		}
		op, err := tx.Post(ctx, model.Movement{Actor: student, Student: student, Order: id, Kind: "order_purchase", Key: key, Amount: -int64(p.Price)})
		if err != nil {
			return err
		}
		p.Stock--
		if _, err = tx.UpdateProduct(ctx, p); err != nil {
			return err
		}
		order, err := tx.Order(ctx, id)
		result = Result{order, op, false}
		return err
	})
	return result, err
}
func conflict(code string) error { return &model.Conflict{Code: code} }

func (s *Service) Orders(ctx context.Context, user int64, status string, page model.Page) ([]model.Order, error) {
	return s.repo.Orders(ctx, user, status, page)
}
func (s *Service) MyOrder(ctx context.Context, user, id int64) (model.Order, error) {
	o, err := s.repo.Order(ctx, id)
	if err == nil && o.StudentID != user {
		return model.Order{}, model.ErrMissing
	}
	return o, err
}
func (s *Service) ByCode(ctx context.Context, code string) (model.Order, error) {
	return s.repo.OrderByCode(ctx, strings.ToUpper(strings.TrimSpace(code)))
}

// StaffActions returns the actions available to the employee viewing the order.
func (s *Service) StaffActions(o model.Order, actor int64) (issue, acceptReturn bool) {
	if o.StudentID == actor {
		return false, false
	}
	return o.Last().Status == "placed", o.Last().Status == "issued" && withinReturnPeriod(o, s.now())
}

func withinReturnPeriod(o model.Order, now time.Time) bool {
	return o.Deadline != nil && !now.After(*o.Deadline)
}

func (s *Service) Transition(ctx context.Context, actor, id int64, to, key string) (Result, error) {
	var result Result
	err := s.repo.Transact(ctx, actor, func(tx Repository) error {
		var old *model.Movement
		if to != "issued" {
			if err := tx.LockKey(ctx, actor, key); err != nil {
				return err
			}
			var err error
			old, err = tx.Movement(ctx, actor, key)
			if err != nil {
				return err
			}
		}
		if err := tx.LockOrder(ctx, id); err != nil {
			return err
		}
		order, err := tx.Order(ctx, id)
		if err != nil {
			return err
		}
		if to == "cancelled" && order.StudentID != actor {
			return model.ErrMissing
		}
		if to != "cancelled" && order.StudentID == actor {
			return model.ErrSelf
		}
		kind := "order_cancel"
		if to == "returned" {
			kind = "order_refund"
		}
		if old != nil {
			if old.Kind != kind || old.Order != id {
				return conflict("idempotency_conflict")
			}
			result = Result{order, old.ID, true}
			return nil
		}
		last := order.Last()
		if to == "issued" && last.Status == "issued" {
			result = Result{Order: order, Repeated: true}
			return nil
		}
		from := "placed"
		if to == "returned" {
			from = "issued"
		}
		if last.Status != from {
			return conflict("order_bad_state")
		}
		now := s.now()
		if to == "returned" && !withinReturnPeriod(order, now) {
			return conflict("return_expired")
		}
		var op int64
		if to != "issued" {
			if _, err := tx.Balance(ctx, order.StudentID, true); err != nil {
				return err
			}
			p, err := tx.Product(ctx, order.ProductID)
			if err != nil {
				return err
			}
			op, err = tx.Post(ctx, model.Movement{Actor: actor, Student: order.StudentID, Order: id, Original: order.PurchaseOperation, Amount: int64(order.Price), Key: key, Kind: kind})
			if err != nil {
				return err
			}
			p.Stock++
			if _, err := tx.UpdateProduct(ctx, p); err != nil {
				return err
			}
		}
		if err := tx.AddEvent(ctx, id, actor, model.Event{Status: to, Revision: last.Revision + 1, At: now}); err != nil {
			return err
		}
		order, err = tx.Order(ctx, id)
		result = Result{Order: order, Operation: op}
		return err
	})
	return result, err
}
