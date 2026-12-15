package service

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

var validUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// SubmitAttendance сдаёт всю ведомость преподавателя. Любая ошибка отменяет
// и уже сохранённые отметки, и проведённые по ним движения.
func (s *Service) SubmitAttendance(ctx context.Context, lessonID, actorID int64, batch a.Batch) (a.Sheet, error) {
	// Запрос может использоваться повторно. Нормализуем ключи и сортируем копию.
	batch.Marks = slices.Clone(batch.Marks)
	keys, err := validateMarks(batch)
	if err != nil {
		return a.Sheet{}, err
	}

	slices.SortFunc(batch.Marks, func(left, right a.Mark) int { return cmp.Compare(left.StudentID, right.StudentID) })
	ids := make([]int64, len(batch.Marks))
	for i, mark := range batch.Marks {
		ids[i] = mark.StudentID
	}

	var result a.Sheet
	err = s.Repo.WriteSheet(ctx, actorID, "", func(ctx context.Context, tx Tx) error {
		state, err := lockSheet(ctx, tx, lessonID, actorID, keys)
		if err != nil {
			return err
		}
		if state.Teacher == nil || *state.Teacher != actorID {
			return a.ErrForbidden
		}
		if *batch.Version != state.Version {
			return a.ErrRevision
		}

		now := s.Now()
		if now.Before(state.Start) {
			return a.ErrNotOpen
		}
		if !now.Before(state.End) {
			return a.ErrLocked
		}

		roster, err := tx.Roster(ctx, lessonID, state.Teacher)
		if err != nil {
			return err
		}

		if err = verifyRoster(roster, batch.Marks, actorID); err != nil {
			return err
		}

		rate, err := tx.Rate(ctx)
		if err != nil {
			return err
		}
		if len(ids) > 0 {
			if err = tx.Points().LockBalances(ctx, ids); err != nil {
				return err
			}
		}

		// Ожидание баланса при параллельной покупке могло продлиться до полуночи.
		if !s.Now().Before(state.End) {
			return a.ErrLocked
		}

		change := markChange{lessonID: lessonID, actorID: actorID, rate: rate}
		for _, mark := range batch.Marks {
			if err = change.apply(ctx, tx, mark); err != nil {
				return err
			}
		}

		result, err = s.finishSheet(ctx, tx, lessonID, state, false)
		return err
	})
	return submitted(result, actorID, err)
}

func validateMarks(batch a.Batch) ([]string, error) {
	if batch.Version == nil || *batch.Version < 0 || batch.Marks == nil {
		return nil, a.ErrValidation
	}

	ids := make(map[int64]bool, len(batch.Marks))
	keys := make([]string, 0, len(batch.Marks))
	for i := range batch.Marks {
		mark := &batch.Marks[i]
		mark.Key = strings.ToLower(mark.Key)
		if ids[mark.StudentID] || !validMark(*mark) {
			return nil, a.ErrValidation
		}

		ids[mark.StudentID] = true
		keys = append(keys, mark.Key)
	}

	slices.Sort(keys)
	if len(slices.Compact(keys)) != len(keys) {
		return nil, a.ErrValidation
	}

	return keys, nil
}

func validMark(mark a.Mark) bool {
	return mark.StudentID > 0 && mark.GroupID > 0 &&
		(mark.Status == a.Present || mark.Status == a.Absent) && validUUID.MatchString(mark.Key)
}

func verifyRoster(roster []a.RosterRow, marks []a.Mark, actor int64) error {
	want := make(map[int64]int, len(roster))
	for _, entry := range roster {
		if !entry.ReadOnly {
			want[entry.StudentID] = entry.GroupID
		}
	}

	for _, m := range marks {
		if m.StudentID == actor {
			return points.ErrSelf
		}
		if want[m.StudentID] != m.GroupID {
			return a.ErrRoster
		}

		delete(want, m.StudentID)
	}

	if len(want) != 0 {
		return a.ErrRoster
	}

	return nil
}
