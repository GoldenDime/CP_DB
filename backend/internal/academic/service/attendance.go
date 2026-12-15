package service

import (
	"context"
	"errors"
	"math"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
)

// Lessons возвращает расписание преподавателя за указанный день или за сегодня по Москве.
func (s *Service) Lessons(ctx context.Context, actor int64, date time.Time) ([]a.Lesson, error) {
	now := s.Now()
	if date.IsZero() {
		date = now.In(s.Location)
	}

	return s.Repo.Lessons(ctx, actor, date, now)
}

// Attendance считает посещаемость за включительный период. Без отметок процент не определён.
func (s *Service) Attendance(ctx context.Context, id int64, from, to time.Time) (a.Attendance, error) {
	lo, hi, err := s.term()
	if err != nil {
		return a.Attendance{}, err
	}
	if from.IsZero() {
		from = lo
	}
	if to.IsZero() {
		to = hi
	}

	if to.Before(from) {
		return a.Attendance{}, a.ErrValidation
	}

	items, err := s.Repo.StudentAttendance(ctx, id, from, to)
	if err != nil {
		return a.Attendance{}, err
	}

	result := a.Attendance{Items: items, Total: len(items), From: from.Format(time.DateOnly), To: to.Format(time.DateOnly)}
	for _, m := range items {
		if m.Status == a.Present {
			result.Present++
		}
	}

	if len(items) > 0 {
		v := math.Round(1000*float64(result.Present)/float64(len(items))) / 10
		result.Percent = &v
	}

	return result, nil
}

func (s *Service) term() (time.Time, time.Time, error) {
	now := s.Now().In(s.Location)
	spring, err := time.ParseInLocation(time.DateOnly, now.Format("2006")+"-"+s.Spring, s.Location)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	autumn, err := time.ParseInLocation(time.DateOnly, now.Format("2006")+"-"+s.Autumn, s.Location)
	if err != nil || !autumn.After(spring) {
		return time.Time{}, time.Time{}, errors.New("invalid calendar configuration")
	}
	if now.Before(spring) {
		return autumn.AddDate(-1, 0, 0), spring.AddDate(0, 0, -1), nil
	}
	if now.Before(autumn) {
		return spring, autumn.AddDate(0, 0, -1), nil
	}

	return autumn, spring.AddDate(1, 0, -1), nil
}
