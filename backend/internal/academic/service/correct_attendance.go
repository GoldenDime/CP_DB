package service

import (
	"context"
	"strings"
	"unicode/utf8"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

// CorrectAttendance исправляет одну отметку без ограничения по времени.
// Причина попадает в аудит, для нового начисления администратор задаёт сумму.
func (s *Service) CorrectAttendance(ctx context.Context, lessonID, actorID int64, c a.Correction) (a.Sheet, error) {
	c.Reason = strings.TrimSpace(c.Reason)
	c.Key = strings.ToLower(c.Key)
	if c.Reason == "" || utf8.RuneCountInString(c.Reason) > 300 || strings.ContainsAny(c.Reason, "@\r\n") {
		return a.Sheet{}, a.ErrValidation
	}
	if c.Version == nil || *c.Version < 0 || !validMark(c.Mark) || c.Amount != nil && *c.Amount <= 0 {
		return a.Sheet{}, a.ErrValidation
	}

	var result a.Sheet
	err := s.Repo.WriteSheet(ctx, actorID, c.Reason, func(ctx context.Context, tx Tx) error {
		state, err := lockSheet(ctx, tx, lessonID, actorID, []string{c.Key})
		if err != nil {
			return err
		}
		if *c.Version != state.Version {
			return a.ErrRevision
		}

		allowed, err := tx.CorrectionAllowed(ctx, lessonID, c.Mark, c.Reason)
		if err != nil {
			return err
		}
		if !allowed {
			return a.ErrValidation
		}

		if err = tx.Points().LockBalances(ctx, []int64{c.StudentID}); err != nil {
			return err
		}
		if c.Status == a.Present && state.Teacher != nil && *state.Teacher == c.StudentID {
			return points.ErrSelf
		}

		change := markChange{lessonID: lessonID, actorID: actorID, correction: true}
		if c.Amount != nil {
			change.rate = *c.Amount
		}

		if err = change.apply(ctx, tx, c.Mark); err != nil {
			return err
		}

		result, err = s.finishSheet(ctx, tx, lessonID, state, true)
		return err
	})
	return submitted(result, actorID, err)
}
