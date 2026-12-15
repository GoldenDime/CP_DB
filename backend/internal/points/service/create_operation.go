package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/points/model"
)

// CreateOperation проводит одно движение и возвращает ID операции.
// Ключ запроса, основание и баланс уже заблокированы вызывающим сценарием.
func (w *Writer) CreateOperation(ctx context.Context, p points.CreateOperationParams) (int64, error) {
	if p.ActorID <= 0 || p.StudentID <= 0 || p.Amount == 0 || p.Key == "" {
		return 0, points.ErrInvalid
	}
	if p.Type == points.AttendanceAward && p.ActorID == p.StudentID {
		return 0, points.ErrSelf
	}

	// Проведённое начисление уже исключает новое начисление за ту же отметку.
	// Поэтому точный повтор распознаём до проверки изменившегося основания.
	previous, err := w.GetOperation(ctx, p.ActorID, p.Key)
	if err != nil {
		return 0, err
	}
	if previous != nil {
		if !previous.Matches(p) {
			return 0, points.ErrConflict
		}
		return previous.ID, nil
	}

	valid, err := w.checkSource(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("check %s source: %w", p.Type, err)
	}
	if !valid {
		return 0, points.ErrInvalid
	}

	id, err := w.repository.InsertOperation(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("record %s: %w", p.Type, err)
	}

	return id, nil
}

func (w *Writer) checkSource(ctx context.Context, p points.CreateOperationParams) (bool, error) {
	attendance := p.AttendanceID > 0 && p.OrderID == 0
	order := p.OrderID > 0 && p.AttendanceID == 0

	switch p.Type {
	case points.AttendanceAward:
		if !attendance || p.Amount <= 0 || p.OriginalID != 0 {
			return false, nil
		}

		mark, err := w.repository.GetAttendanceSource(ctx, p.AttendanceID)
		if err != nil || mark == nil {
			return false, err
		}

		// При административной коррекции автор запроса может отличаться
		// от преподавателя занятия. Начислять преподавателю тоже запрещено.
		return mark.StudentID == p.StudentID && mark.TeacherID != p.StudentID &&
			mark.Status == "present" && !mark.HasActiveAward, nil

	case points.OrderPurchase:
		if !order || p.Amount >= 0 || p.OriginalID != 0 {
			return false, nil
		}

		purchase, err := w.repository.GetPurchaseSource(ctx, p.OrderID)
		if err != nil || purchase == nil {
			return false, err
		}

		return purchase.StudentID == p.StudentID && p.Amount == -purchase.Price, nil

	case points.AttendanceReversal:
		if !attendance || p.Amount >= 0 || p.OriginalID <= 0 {
			return false, nil
		}
		return w.checkCompensation(ctx, p, points.AttendanceAward)

	case points.OrderCancel, points.OrderRefund:
		if !order || p.Amount <= 0 || p.OriginalID <= 0 {
			return false, nil
		}
		return w.checkCompensation(ctx, p, points.OrderPurchase)

	default:
		return false, nil
	}
}

func (w *Writer) checkCompensation(
	ctx context.Context,
	p points.CreateOperationParams,
	wantType points.OperationType,
) (bool, error) {
	original, err := w.repository.GetOriginalOperation(ctx, p.OriginalID)
	if err != nil || original == nil {
		return false, err
	}

	// Ставка за посещение и цена товара могли измениться. Отменить можно
	// только полную исходную сумму, один раз и на счёте того же студента.
	return !original.Compensated &&
		original.Type == wantType &&
		original.StudentID == p.StudentID &&
		original.OrderID == p.OrderID &&
		original.AttendanceID == p.AttendanceID &&
		p.Amount == -original.Amount, nil
}
