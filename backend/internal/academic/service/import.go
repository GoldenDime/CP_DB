package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
)

type Source interface {
	Load(context.Context, string) (a.Schedule, error)
}
type ImportStore interface {
	// A lease spans the fetch and the database transaction and is shared with the CLI.
	ImportUnderLease(context.Context, func(context.Context) (a.Schedule, error), func(context.Context, ImportTx, a.Schedule) error) error
}
type ImportTx interface {
	Slots(context.Context) (map[string]int, error)
	Group(context.Context, a.Group) (int, bool, error)
	Teacher(context.Context, string, string) (int, bool, error)
	Subject(context.Context, string) (int, bool, error)
	Lesson(context.Context, a.ScheduledLesson, int, int, int, []int) (existing, changed bool, err error)
}
type Importer struct {
	Store    ImportStore
	Source   Source
	Now      func() time.Time
	Location *time.Location
	Horizon  int
}
type scheduleKey struct {
	Teacher, Date string
	Slot          int
}
type combined struct {
	row      a.ScheduledLesson
	groups   map[int]bool
	conflict bool
}

func (s Importer) Run(ctx context.Context, file string) (a.ImportResult, error) {
	if s.Horizon <= 0 {
		return a.ImportResult{}, errors.New("invalid import horizon")
	}
	start := s.Now()
	origin := "site"
	if file != "" {
		origin = "file"
	}
	var result a.ImportResult
	err := s.Store.ImportUnderLease(ctx, func(ctx context.Context) (a.Schedule, error) {
		data, err := s.Source.Load(ctx, file)
		if err != nil {
			err = fmt.Errorf("%w: %w", a.ErrSource, err)
		}
		return data, err
	}, func(ctx context.Context, tx ImportTx, data a.Schedule) error {
		var err error
		result, err = s.apply(ctx, tx, data, start)
		return err
	})
	if err != nil && !errors.Is(err, a.ErrBusy) && !errors.Is(err, a.ErrSource) && !errors.Is(err, context.Canceled) {
		err = fmt.Errorf("%w: %w", a.ErrDatabase, err)
	}
	slog.Info("import_run", "source", origin, "started_at", start, "finished_at", s.Now(), "success", err == nil, "counts", result)
	return result, err
}

func (s Importer) apply(ctx context.Context, tx ImportTx, data a.Schedule, start time.Time) (a.ImportResult, error) {
	var stats a.ImportResult
	date := start.In(s.Location)
	begin := date.Format(time.DateOnly)
	end := date.AddDate(0, 0, s.Horizon).Format(time.DateOnly)
	slots, err := tx.Slots(ctx)
	if err != nil {
		return stats, err
	}
	groups := make(map[string]int, len(data.Groups))
	for _, g := range data.Groups {
		id, changed, err := tx.Group(ctx, g)
		if err != nil {
			return stats, err
		}
		groups[g.Number] = id
		stats.Groups++
		if changed {
			stats.Updated++
		}
	}
	entries := map[scheduleKey]*combined{}
	for _, r := range data.Lessons {
		if r.Date < begin || r.Date >= end {
			continue
		}
		slot, ok := slots[r.Start]
		if !ok {
			stats.UnknownSlots++
			slog.Warn("import_unknown_slot", "date", r.Date, "starts_at", r.Start)
			continue
		}
		if r.Kind == "" {
			stats.Unsupported++
			slog.Warn("import_unsupported_kind", "date", r.Date, "slot", slot)
			continue
		}
		g, ok := groups[r.Group]
		if !ok {
			return stats, fmt.Errorf("unrecognized schedule group")
		}
		k := scheduleKey{r.Teacher, r.Date, slot}
		c := entries[k]
		if c == nil {
			entries[k] = &combined{r, map[int]bool{g: true}, false}
			continue
		}
		c.groups[g] = true
		c.conflict = c.conflict || r.Subject != c.row.Subject || r.Kind != c.row.Kind || r.Room != c.row.Room || r.End != c.row.End
	}
	keys := slices.Collect(maps.Keys(entries))
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Teacher != b.Teacher {
			return a.Teacher < b.Teacher
		}
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		return a.Slot < b.Slot
	})
	teachers := map[string]int{}
	subjects := map[string]int{}
	for _, key := range keys {
		c := entries[key]
		if c.conflict {
			stats.Conflicts++
			slog.Warn("import_conflicting_lesson", "teacher_guid", key.Teacher, "date", key.Date, "slot", key.Slot)
			continue
		}
		r := c.row
		t, ok := teachers[r.Teacher]
		if !ok {
			var changed bool
			t, changed, err = tx.Teacher(ctx, r.Teacher, r.TeacherName)
			if err != nil {
				return stats, err
			}
			teachers[r.Teacher] = t
			if changed {
				stats.Updated++
			}
		}
		sub, ok := subjects[r.Subject]
		if !ok {
			var changed bool
			sub, changed, err = tx.Subject(ctx, r.Subject)
			if err != nil {
				return stats, err
			}
			subjects[r.Subject] = sub
			if changed {
				stats.Updated++
			}
		}
		ids := slices.Sorted(maps.Keys(c.groups))
		existing, changed, err := tx.Lesson(ctx, r, t, sub, key.Slot, ids)
		if err != nil {
			return stats, err
		}
		if existing {
			stats.Preserved++
			if changed {
				slog.Warn("import_existing_lesson_changed", "teacher_guid", key.Teacher, "date", key.Date, "slot", key.Slot)
			}
		} else {
			stats.Added++
		}
	}
	return stats, nil
}
