package service

import (
	"context"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

type markChange struct {
	lessonID, actorID int64
	rate              int64
	correction        bool
}

// Ключ операции проверяем даже при совпадении статуса. Он мог относиться
// к другой отметке или к покупке этого пользователя.
func (c markChange) apply(ctx context.Context, tx Tx, mark a.Mark) error {
	old, err := tx.Mark(ctx, c.lessonID, mark.StudentID)
	if err != nil {
		return err
	}
	if old.ID != 0 && old.GroupID != mark.GroupID {
		return a.ErrGroup
	}

	previous, err := tx.Points().GetOperation(ctx, c.actorID, mark.Key)
	if err != nil {
		return err
	}
	if previous != nil {
		return c.checkReplay(old, mark, *previous)
	}
	if old.Status == mark.Status {
		return nil
	}

	if mark.Status == a.Present {
		if c.actorID == mark.StudentID {
			return points.ErrSelf
		}
		if c.rate <= 0 {
			return a.ErrAmount
		}
	}

	id, err := tx.SaveMark(ctx, c.lessonID, mark, old.ID)
	if err != nil {
		return err
	}
	if old.ID == 0 && mark.Status == a.Absent {
		return nil
	}

	op := points.CreateOperationParams{
		ActorID: c.actorID, StudentID: mark.StudentID, AttendanceID: id, Key: mark.Key,
		Type: points.AttendanceAward, Amount: c.rate,
	}
	if mark.Status == a.Absent {
		// Текущая ставка могла измениться. Списываем полную сумму последнего
		// начисления, у которого ещё нет компенсации.
		originalID, amount, err := tx.ActiveAward(ctx, id)
		if err != nil {
			return err
		}

		op.Type = points.AttendanceReversal
		op.OriginalID = originalID
		op.Amount = -amount
	}

	_, err = tx.Points().CreateOperation(ctx, op)
	return err
}

func (c markChange) checkReplay(old a.SavedMark, mark a.Mark, op points.Operation) error {
	if old.ID == 0 || op.AttendanceID != old.ID || op.StudentID != mark.StudentID || old.Status != mark.Status {
		return points.ErrConflict
	}
	if mark.Status == a.Present && (op.Type != points.AttendanceAward || c.correction && c.rate != op.Amount) {
		return points.ErrConflict
	}
	if mark.Status == a.Absent && op.Type != points.AttendanceReversal {
		return points.ErrConflict
	}

	return nil
}
