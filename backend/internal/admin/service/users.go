package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

const teacherRole = "teacher"

// Назначение admin разрешено только через технический bootstrap.
var managedRoles = map[string]bool{"shop": true, teacherRole: true}

// GrantRole добавляет роль активному пользователю. Повторное назначение ничего не меняет.
func (s *Service) GrantRole(ctx context.Context, actor int64, change admin.RoleChange) error {
	if !managedRoles[change.Role] {
		return admin.ErrForbidden
	}

	return s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		user, err := tx.LockUser(ctx, change.UserID)
		if err != nil {
			return fmt.Errorf("lock role recipient: %w", err)
		}
		if !user.Active {
			return admin.ErrUserDisabled
		}

		return tx.GrantRole(ctx, change)
	})
}

// RevokeRole одновременно со снятием teacher освобождает запись преподавателя в расписании.
func (s *Service) RevokeRole(ctx context.Context, actor int64, change admin.RoleChange) error {
	if !managedRoles[change.Role] {
		return admin.ErrForbidden
	}

	return s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		if _, err := tx.LockUser(ctx, change.UserID); err != nil {
			return fmt.Errorf("lock role recipient: %w", err)
		}
		if change.Role == teacherRole {
			if err := tx.DetachTeacher(ctx, change.UserID); err != nil {
				return fmt.Errorf("detach teacher: %w", err)
			}
		}

		return tx.RevokeRole(ctx, change)
	})
}

// Deactivate закрывает доступ ко всем сессиям пользователя, сохраняя историю операций.
func (s *Service) Deactivate(ctx context.Context, actor int64, action admin.UserAction) error {
	reason, err := reasonValue(action.Reason)
	if err != nil {
		return err
	}

	return s.withAdmin(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		// Ведомость должна видеть один состав активных студентов до конца отправки.
		if err := tx.LockRoster(ctx); err != nil {
			return fmt.Errorf("lock attendance roster: %w", err)
		}
		if _, err := tx.LockUser(ctx, action.UserID); err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		if err := tx.Disable(ctx, action.UserID); err != nil {
			return fmt.Errorf("disable user: %w", err)
		}

		return tx.RevokeSessions(ctx, action.UserID)
	})
}

// Anonymize удаляет персональные данные только после закрытия доступа.
// Случайный адрес сохраняет уникальность логина и позволяет распознать повторный запрос.
func (s *Service) Anonymize(ctx context.Context, actor int64, action admin.UserAction) error {
	reason, err := reasonValue(action.Reason)
	if err != nil {
		return err
	}

	return s.withAdmin(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		user, err := tx.LockUser(ctx, action.UserID)
		if err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		if user.Active {
			return admin.ErrUserActive
		}

		const domain = "@anonymized.invalid"
		if strings.HasSuffix(user.Email, domain) {
			return nil
		}

		if err := tx.DetachTeacher(ctx, user.ID); err != nil {
			return fmt.Errorf("detach teacher: %w", err)
		}

		var token [20]byte
		if _, err := rand.Read(token[:]); err != nil {
			return fmt.Errorf("generate anonymous address: %w", err)
		}

		return tx.Anonymize(ctx, user.ID, hex.EncodeToString(token[:])+domain)
	})
}
