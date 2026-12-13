package service

import (
	"context"
	"time"

	d "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
)

// Report names exposed under /admin/reports/{name}.
const (
	ReportSemester          = "semester"
	ReportGroupRanking      = "group-ranking"
	ReportAttendanceMonthly = "attendance-monthly"
)

// maxReportPeriod bounds one request so that a report cannot scan the whole history by mistake.
const maxReportPeriod = 5 * 366 * 24 * time.Hour

var reportSorts = map[string][]string{
	ReportSemester:          {""},
	ReportGroupRanking:      {""},
	ReportAttendanceMonthly: {"", "month", "rate_pct", "group_number"},
}

// Report validates the parameters and runs one analytical report for an administrator.
func (s *Service) Report(ctx context.Context, actor int64, name string, q d.ReportQuery) (d.Rows, error) {
	sorts, ok := reportSorts[name]
	if !ok {
		return nil, a.ErrMissing
	}
	switch {
	case q.From.IsZero() || q.To.IsZero() || !q.From.Before(q.To):
		return nil, a.Invalid("ends_on")
	case q.To.Sub(q.From) > maxReportPeriod:
		return nil, a.Invalid("ends_on")
	case q.GroupID < 0:
		return nil, a.Invalid("group_id")
	case q.MinMarks < 0 || q.MinMarks > 100000:
		return nil, a.Invalid("min_marks")
	case q.Limit < 1 || q.Limit > 100 || q.Offset < 0:
		return nil, a.Invalid("page_size")
	}
	valid := false
	for _, sort := range sorts {
		valid = valid || sort == q.Sort
	}
	if !valid {
		return nil, a.Invalid("sort")
	}
	var rows d.Rows
	err := s.write(ctx, actor, "", func(tx Tx) error {
		var err error
		rows, err = tx.Report(ctx, name, q)
		return err
	})
	return rows, err
}

// RefreshAttendance recomputes the materialized monthly attendance summary.
func (s *Service) RefreshAttendance(ctx context.Context, actor int64) (time.Time, error) {
	var at time.Time
	err := s.write(ctx, actor, "", func(tx Tx) error {
		var err error
		at, err = tx.RefreshAttendance(ctx)
		return err
	})
	return at, err
}
