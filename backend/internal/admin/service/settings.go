package service

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

var domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

var parameterBounds = map[string]struct{ min, max int }{
	"points_per_lesson":   {1, 9999},
	"return_days":         {0, 999},
	"code_window_minutes": {1, 60},
}

// SetParameter меняет значение и сохраняет идентификатор администратора.
func (s *Service) SetParameter(ctx context.Context, actor int64, code, value string) error {
	if err := validateParameter(code, value); err != nil {
		return err
	}

	return s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		return tx.SetParameter(ctx, code, value, actor)
	})
}

func validateParameter(code, value string) error {
	if len(value) > 255 {
		return admin.InvalidField("value")
	}
	if code == "email_domains" {
		// Первый домен определяет студентов, порядок входного списка сохраняем.
		seen := map[string]bool{}
		for _, domain := range strings.Split(value, ",") {
			if !domainPattern.MatchString(domain) || seen[domain] {
				return admin.InvalidField("value")
			}
			seen[domain] = true
		}

		return nil
	}

	bounds, ok := parameterBounds[code]
	if !ok {
		return admin.InvalidField("code")
	}

	n, err := strconv.Atoi(value)
	if err != nil || strconv.Itoa(n) != value || n < bounds.min || n > bounds.max {
		return admin.InvalidField("value")
	}

	return nil
}

// CreateSlot добавляет пару в расписание звонков. Занятый номер даёт конфликт.
func (s *Service) CreateSlot(ctx context.Context, actor int64, slot admin.Slot) error {
	if err := validateSlot(slot); err != nil {
		return err
	}

	return s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		return tx.CreateSlot(ctx, slot)
	})
}

// UpdateSlot разрешает менять время только для пары, на которую ещё нет ссылок из занятий.
func (s *Service) UpdateSlot(ctx context.Context, actor int64, slot admin.Slot) error {
	if err := validateSlot(slot); err != nil {
		return err
	}

	return s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		// До записи нового времени импорт не должен успеть добавить занятие в эту пару.
		exists, err := tx.LockSlot(ctx, slot.Number)
		if err != nil {
			return fmt.Errorf("lock time slot: %w", err)
		}
		if !exists {
			return admin.ErrMissing
		}

		used, err := tx.SlotUsed(ctx, slot.Number)
		if err != nil {
			return fmt.Errorf("check time slot usage: %w", err)
		}
		if used {
			return admin.ErrSlotInUse
		}

		return tx.UpdateSlot(ctx, slot)
	})
}

func validateSlot(slot admin.Slot) error {
	start, err := time.Parse("15:04", slot.Start)
	if err != nil {
		return admin.InvalidField("starts_at")
	}

	end, err := time.Parse("15:04", slot.End)
	if err != nil || !end.After(start) {
		return admin.InvalidField("ends_at")
	}
	if slot.Number < 1 || slot.Number > 10 {
		return admin.InvalidField("slot_no")
	}

	return nil
}
