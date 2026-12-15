package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
)

// Repository читает данные счёта и сверяет остаток одного студента за транзакцию.
type Repository interface {
	// GetBalance возвращает текущий баланс студента для показа без блокировки счёта.
	GetBalance(ctx context.Context, studentID int64) (points.Balance, error)

	// GetMovements возвращает страницу истории операций студента и общее число операций по фильтру.
	GetMovements(context.Context, points.GetMovementsParams) (points.Movements, error)

	// NextStudents выбирает следующую порцию ID студентов для сверки, начиная строго после указанного
	// ID.
	NextStudents(ctx context.Context, after int64, limit int) ([]int64, error)

	// CheckBalance сверяет баланс с суммой движений под блокировкой и возвращает true, если исправил
	// расхождение.
	CheckBalance(ctx context.Context, studentID int64) (bool, error)
}

// Service обслуживает просмотр баллов и фоновую сверку.
type Service struct {
	repository Repository
}

// New создаёт сервис, общий для HTTP, команды сверки и фоновой задачи.
func New(repository Repository) *Service {
	return &Service{repository: repository}
}

// GetBalance возвращает остаток для показа студенту. Решение о покупке
// принимается по повторному чтению под блокировкой в Writer.LockBalance.
func (s *Service) GetBalance(ctx context.Context, studentID int64) (points.Balance, error) {
	balance, err := s.repository.GetBalance(ctx, studentID)
	if err != nil {
		return points.Balance{}, fmt.Errorf("get student balance: %w", err)
	}

	return balance, nil
}

// Клиент поддерживает два имени фильтра операций по заказам.
var movementKinds = map[string]string{
	"":           "all",
	"all":        "all",
	"attendance": "attendance",
	"purchase":   "purchase",
	"orders":     "purchase",
}

// GetMovements проверяет параметры страницы и возвращает историю одного студента.
func (s *Service) GetMovements(ctx context.Context, p points.GetMovementsParams) (points.Movements, error) {
	kind, ok := movementKinds[p.Kind]
	if !ok || p.Page < 1 || p.Page > 10_000_000 || p.Size < 1 || p.Size > 100 {
		return points.Movements{}, points.ErrValidation
	}
	if !p.To.IsZero() && p.To.Before(p.From) {
		return points.Movements{}, points.ErrValidation
	}

	p.Kind = kind
	history, err := s.repository.GetMovements(ctx, p)
	if err != nil {
		return points.Movements{}, fmt.Errorf("get student movements: %w", err)
	}

	return history, nil
}
