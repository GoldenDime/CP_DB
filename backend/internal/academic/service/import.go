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

	a "github.com/goldendime/it_project/backend/internal/academic/model"
)

type Source interface {
	// Load загружает расписание из источника для последующего импорта.
	Load(context.Context, string) (a.Schedule, error)
}

type ImportStore interface {
	// ImportUnderLease удерживает общую для CLI и воркера блокировку от загрузки расписания до фиксации
	// данных.
	ImportUnderLease(context.Context, func(context.Context) (a.Schedule, error), func(context.Context, ImportTx, a.Schedule) error) error
}

type ImportTx interface {
	// Slots сопоставляет время начала занятия с номером пары и блокирует сетку от изменений на время
	// импорта.
	Slots(context.Context) (map[string]int, error)

	// Group находит или создаёт группу и возвращает её ID и признак изменения данных.
	Group(context.Context, a.Group) (int, bool, error)

	// Teacher находит преподавателя по коду МАИ, при необходимости создаёт запись или обновляет ФИО.
	Teacher(context.Context, string, string) (int, bool, error)

	// Subject находит предмет по названию и сообщает, пришлось ли создать запись.
	Subject(context.Context, string) (int, bool, error)

	// FindLesson ищет занятие по преподавателю, дате и номеру пары. Возвращает nil, если занятия нет.
	FindLesson(context.Context, LessonKey) (*LessonDetails, error)

	// CreateLesson сохраняет новое занятие вместе со всеми его группами.
	CreateLesson(context.Context, LessonKey, LessonDetails) error
}

// LessonKey — естественный ключ занятия в расписании.
type LessonKey struct {
	TeacherID int
	Date      string
	Slot      int
}

// LessonDetails содержит сохраняемые атрибуты занятия. Группы отсортированы по ID.
type LessonDetails struct {
	SubjectID  int
	Kind, Room string
	Groups     []int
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

// Run загружает весь источник до начала транзакции. Ошибка одной группы
// не должна оставлять в базе частично обновлённое расписание.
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

	entries, err := combineLessons(data.Lessons, begin, end, slots, groups, &stats)
	if err != nil {
		return stats, err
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

		lesson := LessonKey{TeacherID: t, Date: key.Date, Slot: key.Slot}
		details := LessonDetails{SubjectID: sub, Kind: r.Kind, Room: r.Room, Groups: slices.Sorted(maps.Keys(c.groups))}
		old, err := tx.FindLesson(ctx, lesson)
		if err != nil {
			return stats, err
		}
		if old != nil {
			// Исторический состав нужен для ведомости даже при изменении источника.
			stats.Preserved++
			if old.SubjectID != sub || old.Kind != r.Kind || old.Room != r.Room || !slices.Equal(old.Groups, details.Groups) {
				stats.Conflicts++
				slog.Warn("import_existing_lesson_changed", "teacher_guid", key.Teacher, "date", key.Date, "slot", key.Slot)
			}

			continue
		}

		if err = tx.CreateLesson(ctx, lesson, details); err != nil {
			return stats, err
		}

		stats.Added++
	}

	return stats, nil
}

// Для поточной лекции один и тот же ключ встречается в расписаниях нескольких групп.
// При несовместимых атрибутах пропускаем весь ключ, чтобы не выбрать случайную версию.
func combineLessons(lessons []a.ScheduledLesson, begin, end string, slots, groups map[string]int, stats *a.ImportResult) (map[scheduleKey]*combined, error) {
	entries := map[scheduleKey]*combined{}
	for _, r := range lessons {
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
			return nil, errors.New("unrecognized schedule group")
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

	return entries, nil
}
