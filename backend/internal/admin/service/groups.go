package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

// MoveStudent изменяет текущую группу. Уже выставленные отметки сохраняют историческую группу.
func (s *Service) MoveStudent(ctx context.Context, actor int64, transfer admin.StudentTransfer) error {
	reason, err := reasonValue(transfer.Reason)
	if err != nil {
		return err
	}
	if transfer.GroupID <= 0 {
		return admin.InvalidField("group_id")
	}

	return s.withAdmin(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		// До завершения параллельной отправки ведомости её состав должен оставаться прежним.
		if err := tx.LockRoster(ctx); err != nil {
			return fmt.Errorf("lock attendance roster: %w", err)
		}

		return tx.MoveStudent(ctx, transfer)
	})
}

// PromoteGroups сохраняет идентификаторы групп и пропускает уже выполненные переводы.
// Если хотя бы одна группа изменилась вне этой заявки, откатываем весь переход.
func (s *Service) PromoteGroups(ctx context.Context, actor int64, mapping []admin.GroupChange, reason string) error {
	reason, err := reasonValue(reason)
	if err != nil {
		return err
	}

	if err := validateMapping(mapping); err != nil {
		return err
	}

	// Две заявки с общими группами берут блокировки в одном порядке.
	order := slices.Clone(mapping)
	slices.SortFunc(order, func(a, b admin.GroupChange) int { return cmp.Compare(a.ID, b.ID) })

	return s.withAdmin(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		changed := make([]admin.GroupChange, 0, len(order))
		for _, change := range order {
			current, err := tx.LockGroup(ctx, change.ID)
			if err != nil {
				return fmt.Errorf("lock group %d: %w", change.ID, err)
			}
			if current.Number == change.NewNumber && current.Course == change.NewCourse {
				continue
			}
			if current.Number != change.OldNumber || current.Course != change.OldCourse {
				return admin.ErrGroupConflict
			}

			changed = append(changed, change)
		}

		// UNIQUE проверяется сразу. Временные номера позволяют двум группам обменяться номерами.
		for _, change := range changed {
			var token [12]byte
			if _, err := rand.Read(token[:]); err != nil {
				return fmt.Errorf("generate temporary group number: %w", err)
			}

			temp := admin.GroupState{Number: "~" + hex.EncodeToString(token[:]), Course: change.OldCourse}
			if err := tx.RenameGroup(ctx, change.ID, temp); err != nil {
				return fmt.Errorf("release group number: %w", err)
			}
		}

		for _, change := range changed {
			next := admin.GroupState{Number: change.NewNumber, Course: change.NewCourse}
			if err := tx.RenameGroup(ctx, change.ID, next); err != nil {
				return fmt.Errorf("rename group %d: %w", change.ID, err)
			}
		}

		return nil
	})
}

func validateMapping(mapping []admin.GroupChange) error {
	if len(mapping) == 0 || len(mapping) > 3000 {
		return admin.InvalidField("mapping")
	}

	ids := make(map[int]bool, len(mapping))
	names := make(map[string]bool, len(mapping))
	for _, change := range mapping {
		if change.ID <= 0 || ids[change.ID] || names[change.NewNumber] {
			return admin.InvalidField("mapping")
		}
		if strings.TrimSpace(change.OldNumber) == "" || strings.TrimSpace(change.NewNumber) == "" ||
			utf8.RuneCountInString(change.NewNumber) > 30 {
			return admin.InvalidField("mapping")
		}
		if change.OldCourse < 1 || change.OldCourse > 6 || change.NewCourse < 1 || change.NewCourse > 6 {
			return admin.InvalidField("mapping")
		}

		ids[change.ID] = true
		names[change.NewNumber] = true
	}

	return nil
}
