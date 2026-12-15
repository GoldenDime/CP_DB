package service

import (
	"context"
	"strings"
	"time"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

type Result struct {
	Order     model.Order
	Operation int64
	Repeated  bool
}

// Orders возвращает страницу заказов студента от новых к старым.
func (s *Service) Orders(ctx context.Context, user int64, status string, page model.Page) ([]model.Order, error) {
	return s.repo.Orders(ctx, user, status, page)
}

// MyOrder скрывает от студента существование чужого заказа.
func (s *Service) MyOrder(ctx context.Context, user, id int64) (model.Order, error) {
	o, err := s.repo.Order(ctx, id)
	if err == nil && o.StudentID != user {
		return model.Order{}, model.ErrMissing
	}

	return o, err
}

// ByCode находит заказ по коду выдачи независимо от регистра.
func (s *Service) ByCode(ctx context.Context, code string) (model.Order, error) {
	return s.repo.OrderByCode(ctx, strings.ToUpper(strings.TrimSpace(code)))
}

// StaffActions определяет доступные сотруднику действия на момент просмотра.
func (s *Service) StaffActions(o model.Order, actor int64) (issue, acceptReturn bool) {
	if o.StudentID == actor {
		return false, false
	}
	return o.Last().Status == model.Placed, o.Last().Status == model.Issued && withinReturnPeriod(o, s.now())
}

func withinReturnPeriod(o model.Order, now time.Time) bool {
	return o.Deadline != nil && !now.After(*o.Deadline)
}
