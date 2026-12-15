package service

import (
	"context"
	"fmt"
	"time"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

const (
	ReportSemester          = "semester"
	ReportGroupRanking      = "group-ranking"
	ReportAttendanceMonthly = "attendance-monthly"

	// Ограничение периода защищает от случайного чтения всей истории.
	maxReportPeriod = 5 * 366 * 24 * time.Hour
)

var reportSorts = map[string]map[string]bool{
	ReportSemester:          {"": true},
	ReportGroupRanking:      {"": true},
	ReportAttendanceMonthly: {"": true, "month": true, "rate_pct": true, "group_number": true},
}

// Report выполняет один из трёх отчётов. Допустимые сортировки зависят от отчёта.
func (s *Service) Report(ctx context.Context, actor int64, name string, q admin.ReportQuery) (admin.Rows, error) {
	sorts, ok := reportSorts[name]
	if !ok {
		return nil, admin.ErrMissing
	}

	switch {
	case q.From.IsZero() || q.To.IsZero() || !q.From.Before(q.To) || q.To.Sub(q.From) > maxReportPeriod:
		return nil, admin.InvalidField("ends_on")
	case q.GroupID < 0:
		return nil, admin.InvalidField("group_id")
	case q.MinMarks < 0 || q.MinMarks > 100000:
		return nil, admin.InvalidField("min_marks")
	case q.Limit < 1 || q.Limit > 100 || q.Offset < 0:
		return nil, admin.InvalidField("page_size")
	case !sorts[q.Sort]:
		return nil, admin.InvalidField("sort")
	}

	var rows admin.Rows
	err := s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		var err error
		rows, err = tx.Report(ctx, name, q)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("run %s report: %w", name, err)
	}

	return rows, nil
}

// RefreshAttendance обновляет материализованный отчёт по запросу администратора.
func (s *Service) RefreshAttendance(ctx context.Context, actor int64) (time.Time, error) {
	var at time.Time
	err := s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		var err error
		at, err = tx.RefreshAttendance(ctx)
		return err
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("refresh attendance: %w", err)
	}

	return at, nil
}
