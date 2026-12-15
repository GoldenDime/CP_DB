package service

import (
	"context"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

var namePattern = regexp.MustCompile(`^[А-Яа-яЁёA-Za-z -]{2,150}$`)

// CreateTeacher связывает новую учётную запись с GUID из расписания.
// При повторе для той же почты возвращает идентификаторы без пароля.
func (s *Service) CreateTeacher(ctx context.Context, actor int64, in admin.NewTeacher) (admin.Provisioned, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 255 || strings.ContainsAny(email, "\r\n") {
		return admin.Provisioned{}, admin.InvalidField("email")
	}

	name := strings.TrimSpace(in.Name)
	if !namePattern.MatchString(name) || strings.Trim(name, " -") == "" {
		return admin.Provisioned{}, admin.InvalidField("full_name")
	}
	if in.GUID == "" || len(in.GUID) > 50 {
		return admin.Provisioned{}, admin.InvalidField("teacher_guid")
	}

	// Хеширование не должно удерживать блокировку строки преподавателя.
	password, hash, err := s.passwords.Temporary(ctx)
	if err != nil {
		return admin.Provisioned{}, fmt.Errorf("generate temporary password: %w", err)
	}

	var result admin.Provisioned
	err = s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		teacher, err := tx.LockTeacherByGUID(ctx, in.GUID)
		if err != nil {
			return fmt.Errorf("lock teacher by GUID: %w", err)
		}
		if teacher.UserID != 0 {
			user, err := tx.LockUser(ctx, teacher.UserID)
			if err != nil {
				return fmt.Errorf("lock linked user: %w", err)
			}
			if !user.Active || !user.Teacher || user.Email != email {
				return admin.ErrTeacherLinked
			}

			result = admin.Provisioned{TeacherID: teacher.ID, UserID: user.ID}
			return nil
		}

		id, err := tx.AddTeacherUser(ctx, admin.TeacherUser{Name: name, Email: email, PasswordHash: hash})
		if err != nil {
			return fmt.Errorf("create teacher user: %w", err)
		}

		if err := tx.GrantRole(ctx, admin.RoleChange{UserID: id, Role: teacherRole}); err != nil {
			return fmt.Errorf("grant teacher role: %w", err)
		}
		if err := tx.AttachTeacher(ctx, admin.TeacherLink{TeacherID: teacher.ID, UserID: id}); err != nil {
			return fmt.Errorf("link teacher: %w", err)
		}

		result = admin.Provisioned{UserID: id, TeacherID: teacher.ID, Password: password}
		return nil
	})
	if err != nil {
		return admin.Provisioned{}, err
	}

	return result, nil
}

// BindTeacher связывает расписание с действующим пользователем, у которого уже есть роль teacher.
func (s *Service) BindTeacher(ctx context.Context, actor int64, link admin.TeacherLink) error {
	reason, err := reasonValue(link.Reason)
	if err != nil {
		return err
	}
	if link.UserID <= 0 {
		return admin.InvalidField("user_id")
	}

	return s.withAdmin(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		user, err := tx.LockUser(ctx, link.UserID)
		if err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		if !user.Active || !user.Teacher {
			return admin.ErrTeacherRoleRequired
		}

		teacher, err := tx.LockTeacher(ctx, link.TeacherID)
		if err != nil {
			return fmt.Errorf("lock teacher: %w", err)
		}
		if teacher.UserID == link.UserID {
			return nil
		}
		if teacher.UserID != 0 {
			return admin.ErrTeacherLinked
		}

		return tx.AttachTeacher(ctx, link)
	})
}

// TemporaryPassword перевыпускает пароль до завершения первого входа.
// Старое значение и все сессии прекращают действовать одновременно.
func (s *Service) TemporaryPassword(ctx context.Context, actor int64, action admin.TeacherAction) (admin.Provisioned, error) {
	reason, err := reasonValue(action.Reason)
	if err != nil {
		return admin.Provisioned{}, err
	}

	password, hash, err := s.passwords.Temporary(ctx)
	if err != nil {
		return admin.Provisioned{}, fmt.Errorf("generate temporary password: %w", err)
	}

	var result admin.Provisioned
	err = s.withAdmin(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		teacher, err := tx.LockTeacher(ctx, action.TeacherID)
		if err != nil {
			return fmt.Errorf("lock teacher: %w", err)
		}
		if teacher.UserID == 0 {
			return admin.ErrTeacherNotLinked
		}

		user, err := tx.LockUser(ctx, teacher.UserID)
		if err != nil {
			return fmt.Errorf("lock linked user: %w", err)
		}
		if !user.Active || !user.Teacher {
			return admin.ErrPasswordDisabled
		}
		if !user.Pending {
			return admin.ErrOnboardingCompleted
		}

		if err := tx.ReplacePassword(ctx, user.ID, hash); err != nil {
			return fmt.Errorf("replace temporary password: %w", err)
		}
		if err := tx.RevokeSessions(ctx, user.ID); err != nil {
			return fmt.Errorf("revoke teacher sessions: %w", err)
		}

		result = admin.Provisioned{UserID: user.ID, TeacherID: teacher.ID, Password: password}
		return nil
	})
	if err != nil {
		return admin.Provisioned{}, err
	}

	return result, nil
}
