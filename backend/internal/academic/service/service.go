package service

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	p "github.com/goldendime/it_project/backend/internal/points/pkg"
)

type Repository interface {
	Transaction(context.Context, int64, string, bool, func(Tx) error) error
	Lessons(context.Context, int64, time.Time, time.Time) ([]a.Lesson, error)
	Balance(context.Context, int64) (a.Balance, error)
	Movements(context.Context, int64, time.Time, time.Time, string, int, int) (a.Movements, error)
	StudentAttendance(context.Context, int64, time.Time, time.Time) ([]a.StudentMark, error)
}
type Tx interface {
	LockKey(context.Context, int64, string) error
	LockRoster(context.Context) error
	LockBalances(context.Context, []int64) error
	LessonState(context.Context, int64, bool) (a.SheetState, error)
	Roster(context.Context, int64, *int64) ([]a.RosterRow, error)
	CorrectionAllowed(context.Context, int64, a.Mark, string) (bool, error)
	Rate(context.Context) (int64, error)
	Mark(context.Context, int64, int64) (id int64, status string, group int, err error)
	SaveMark(context.Context, int64, a.Mark, int64) (int64, error)
	FindOperation(context.Context, int64, string) (*p.Operation, error)
	ActiveAward(context.Context, int64) (id, amount int64, err error)
	Post(context.Context, p.Operation) (int64, error)
	FinishSheet(context.Context, int64, time.Time) (int64, *time.Time, error)
}
type Service struct {
	Repo           Repository
	Now            func() time.Time
	Location       *time.Location
	Spring, Autumn string
}

var validUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func (s *Service) Sheet(ctx context.Context, id, actor int64, admin bool) (a.Sheet, error) {
	var result a.Sheet
	err := s.Repo.Transaction(ctx, 0, "", true, func(tx Tx) error {
		st, err := tx.LessonState(ctx, id, false)
		if err != nil {
			return err
		}
		if !admin && (st.Teacher == nil || *st.Teacher != actor) {
			return a.Problem{Status: 403, Code: "forbidden"}
		}
		result, err = s.sheet(ctx, tx, id, st, admin)
		return err
	})
	if err == nil {
		slog.Info("attendance_list_opened", "user_id", actor, "lesson_id", id)
	}
	return result, err
}

func (s *Service) sheet(ctx context.Context, tx Tx, id int64, st a.SheetState, admin bool) (a.Sheet, error) {
	rows, err := tx.Roster(ctx, id, st.Teacher)
	now := s.Now()
	return a.Sheet{LessonID: id, Version: st.Version, Submitted: st.Submitted, CanEdit: admin || !now.Before(st.Start) && now.Before(st.End), Marks: rows}, err
}

func validateMarks(b a.Batch) ([]string, error) {
	if b.Version == nil || *b.Version < 0 || b.Marks == nil {
		return nil, a.Problem{Status: 422, Code: "validation_error"}
	}
	ids := map[int64]bool{}
	keys := make([]string, 0, len(b.Marks))
	for i := range b.Marks {
		m := &b.Marks[i]
		m.Key = strings.ToLower(m.Key)
		if m.StudentID <= 0 || m.GroupID <= 0 || ids[m.StudentID] || m.Status != "present" && m.Status != "absent" || !validUUID.MatchString(m.Key) {
			return nil, a.Problem{Status: 422, Code: "validation_error"}
		}
		ids[m.StudentID] = true
		keys = append(keys, m.Key)
	}
	slices.Sort(keys)
	if len(slices.Compact(slices.Clone(keys))) != len(keys) {
		return nil, a.Problem{Status: 422, Code: "validation_error"}
	}
	return keys, nil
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
			return p.ErrSelf
		}
		if want[m.StudentID] != m.GroupID {
			return a.Problem{Status: 409, Code: "attendance_roster_conflict"}
		}
		delete(want, m.StudentID)
	}
	if len(want) != 0 {
		return a.Problem{Status: 409, Code: "attendance_roster_conflict"}
	}
	return nil
}
func (s *Service) Save(ctx context.Context, id, actor int64, b a.Batch, c *a.Correction) (a.Sheet, error) {
	var result a.Sheet
	b.Marks = slices.Clone(b.Marks)
	admin := c != nil
	reason := ""
	if admin {
		reason = strings.TrimSpace(c.Reason)
		if reason == "" || len([]rune(reason)) > 300 || strings.ContainsAny(reason, "@\r\n") || c.Amount != nil && *c.Amount <= 0 {
			return result, a.Problem{Status: 422, Code: "validation_error"}
		}
	}
	keys, err := validateMarks(b)
	if err != nil {
		return result, err
	}
	sort.Slice(b.Marks, func(i, j int) bool { return b.Marks[i].StudentID < b.Marks[j].StudentID })
	err = s.Repo.Transaction(ctx, actor, reason, false, func(tx Tx) error {
		for _, key := range keys {
			if err := tx.LockKey(ctx, actor, key); err != nil {
				return err
			}
		}
		if err := tx.LockRoster(ctx); err != nil {
			return err
		}
		st, err := tx.LessonState(ctx, id, true)
		if err != nil {
			return err
		}
		if !admin && (st.Teacher == nil || *st.Teacher != actor) {
			return a.Problem{Status: 403, Code: "forbidden"}
		}
		if *b.Version != st.Version {
			return a.Problem{Status: 409, Code: "attendance_revision_conflict"}
		}
		var rate int64
		if admin {
			allowed, err := tx.CorrectionAllowed(ctx, id, b.Marks[0], reason)
			if err != nil {
				return err
			}
			if !allowed {
				return a.Problem{Status: 422, Code: "validation_error"}
			}
			if c.Amount != nil {
				rate = *c.Amount
			}
		} else {
			now := s.Now()
			if now.Before(st.Start) {
				return a.Problem{Status: 409, Code: "attendance_not_open"}
			}
			if !now.Before(st.End) {
				return a.Problem{Status: 409, Code: "attendance_locked"}
			}
			roster, err := tx.Roster(ctx, id, st.Teacher)
			if err != nil {
				return err
			}
			if err = verifyRoster(roster, b.Marks, actor); err != nil {
				return err
			}
			rate, err = tx.Rate(ctx)
			if err != nil {
				return err
			}
		}
		ids := make([]int64, 0, len(b.Marks))
		for _, m := range b.Marks {
			ids = append(ids, m.StudentID)
		}
		if len(ids) > 0 {
			if err := tx.LockBalances(ctx, ids); err != nil {
				return err
			}
		}
		if !admin && !s.Now().Before(st.End) {
			return a.Problem{Status: 409, Code: "attendance_locked"}
		}
		for _, m := range b.Marks {
			if m.Status == "present" && st.Teacher != nil && m.StudentID == *st.Teacher {
				return p.ErrSelf
			}
			if err := saveMark(ctx, tx, id, actor, m, rate, admin); err != nil {
				return err
			}
		}
		st.Version, st.Submitted, err = tx.FinishSheet(ctx, id, s.Now())
		if err != nil {
			return err
		}
		result, err = s.sheet(ctx, tx, id, st, admin)
		return err
	})
	if err == nil {
		slog.Info("attendance_submitted", "user_id", actor, "lesson_id", id, "revision", result.Version)
	}
	return result, err
}

func saveMark(ctx context.Context, tx Tx, lesson, actor int64, m a.Mark, rate int64, admin bool) error {
	id, oldStatus, groupID, err := tx.Mark(ctx, lesson, m.StudentID)
	if err != nil {
		return err
	}
	if id != 0 && groupID != m.GroupID {
		return a.Problem{Status: 422, Code: "student_not_in_lesson"}
	}
	prev, err := tx.FindOperation(ctx, actor, m.Key)
	if err != nil {
		return err
	}
	if prev != nil {
		if id == 0 || prev.AttendanceID != id || prev.StudentID != m.StudentID || oldStatus != m.Status ||
			m.Status == "present" && (prev.Type != "attendance_award" || admin && rate != prev.Amount) ||
			m.Status == "absent" && prev.Type != "attendance_reversal" {
			return p.ErrConflict
		}
		return nil
	}
	if oldStatus == m.Status {
		return nil
	}
	if m.Status == "present" {
		if actor == m.StudentID {
			return p.ErrSelf
		}
		if rate <= 0 {
			return a.Problem{Status: 422, Code: "amount_required"}
		}
	}
	id, err = tx.SaveMark(ctx, lesson, m, id)
	if err != nil {
		return err
	}
	if oldStatus == "" && m.Status == "absent" {
		return nil
	}
	op := p.Operation{ActorID: actor, StudentID: m.StudentID, AttendanceID: id, Key: m.Key, Type: "attendance_award", Amount: rate}
	if m.Status == "absent" {
		op.Type = "attendance_reversal"
		var amount int64
		op.OriginalID, amount, err = tx.ActiveAward(ctx, id)
		if err != nil {
			return err
		}
		op.Amount = -amount
	}
	_, err = tx.Post(ctx, op)
	return err
}
func (s *Service) Lessons(ctx context.Context, actor int64, date time.Time) ([]a.Lesson, error) {
	if date.IsZero() {
		date = s.Now().In(s.Location)
	}
	return s.Repo.Lessons(ctx, actor, date, s.Now())
}
func (s *Service) Balance(ctx context.Context, id int64) (a.Balance, error) {
	return s.Repo.Balance(ctx, id)
}
func (s *Service) Movements(ctx context.Context, id int64, from, to time.Time, kind string, page, size int) (a.Movements, error) {
	switch kind {
	case "", "all":
		kind = "all"
	case "attendance":
	case "purchase", "orders":
		kind = "purchase"
	default:
		return a.Movements{}, a.Problem{Status: 422, Code: "validation_error"}
	}
	if page < 1 || page > 10000000 || size < 1 || size > 100 || !to.IsZero() && to.Before(from) {
		return a.Movements{}, a.Problem{Status: 422, Code: "validation_error"}
	}
	return s.Repo.Movements(ctx, id, from, to, kind, page, size)
}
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
		return a.Attendance{}, a.Problem{Status: 422, Code: "validation_error"}
	}
	items, err := s.Repo.StudentAttendance(ctx, id, from, to)
	if err != nil {
		return a.Attendance{}, err
	}
	result := a.Attendance{Items: items, Total: len(items), From: from.Format(time.DateOnly), To: to.Format(time.DateOnly)}
	for _, m := range items {
		if m.Status == "present" {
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
