package service

import (
	"context"
	"log/slog"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
)

// Sheet показывает ведомость ведущему преподавателю или администратору.
func (s *Service) Sheet(ctx context.Context, lessonID, actorID int64, admin bool) (a.Sheet, error) {
	var result a.Sheet
	err := s.Repo.ReadSheet(ctx, func(ctx context.Context, tx SheetReader) error {
		state, err := tx.LessonState(ctx, lessonID)
		if err != nil {
			return err
		}
		if !admin && (state.Teacher == nil || *state.Teacher != actorID) {
			return a.ErrForbidden
		}

		result, err = s.sheet(ctx, tx, lessonID, state, admin)
		return err
	})
	if err != nil {
		return a.Sheet{}, err
	}

	slog.Info("attendance_list_opened", "user_id", actorID, "lesson_id", lessonID)
	return result, nil
}

func (s *Service) sheet(ctx context.Context, tx SheetReader, id int64, state a.SheetState, admin bool) (a.Sheet, error) {
	rows, err := tx.Roster(ctx, id, state.Teacher)
	if err != nil {
		return a.Sheet{}, err
	}

	now := s.Now()
	return a.Sheet{
		LessonID: id, Version: state.Version, Submitted: state.Submitted,
		CanEdit: admin || !now.Before(state.Start) && now.Before(state.End),
		Marks:   rows,
	}, nil
}

// Блокировки берём в одном порядке для обоих сценариев. Ключи отсортированы
// заранее, затем защищаем состав групп от перевода и занятие от другой сдачи.
func lockSheet(ctx context.Context, tx Tx, lessonID, actorID int64, keys []string) (a.SheetState, error) {
	for _, key := range keys {
		if err := tx.Points().LockKey(ctx, actorID, key); err != nil {
			return a.SheetState{}, err
		}
	}

	if err := tx.LockRoster(ctx); err != nil {
		return a.SheetState{}, err
	}

	return tx.LessonState(ctx, lessonID)
}

// Ревизия растёт при каждой сдаче, в том числе при пустом списке.
func (s *Service) finishSheet(ctx context.Context, tx Tx, id int64, state a.SheetState, admin bool) (a.Sheet, error) {
	var err error
	state.Version, state.Submitted, err = tx.FinishSheet(ctx, id, s.Now())
	if err != nil {
		return a.Sheet{}, err
	}

	return s.sheet(ctx, tx, id, state, admin)
}

func submitted(sheet a.Sheet, actorID int64, err error) (a.Sheet, error) {
	if err != nil {
		return a.Sheet{}, err
	}

	slog.Info("attendance_submitted", "user_id", actorID, "lesson_id", sheet.LessonID, "revision", sheet.Version)
	return sheet, nil
}
