package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Faculties возвращает справочник факультетов по названию.
func (s *Service) Faculties(ctx context.Context) ([]users.Faculty, error) {
	return s.repo.Faculties(ctx)
}

// Groups возвращает группы по номеру. Нулевое значение отключает соответствующий фильтр.
func (s *Service) Groups(ctx context.Context, faculty, course int) ([]users.Group, error) {
	if faculty < 0 || course < 0 || course > 6 {
		return nil, users.Invalid("group_filter")
	}
	return s.repo.Groups(ctx, faculty, course)
}

// Enroll один раз создаёт профиль студента и нулевой баланс в общей транзакции.
// Последующий перевод в другую группу доступен только администратору.
func (s *Service) Enroll(ctx context.Context, p users.Profile, group int) (users.Enrollment, error) {
	result := users.Enrollment{StudentID: p.ID, GroupID: group}
	if group <= 0 {
		return result, users.Invalid("group_id")
	}

	err := s.repo.Within(ctx, p.ID, func(ctx context.Context, tx Tx) error {
		// Состав группы не должен меняться во время отправки ведомости.
		// Та же блокировка используется при переводе студента администратором.
		if err := tx.LockRoster(ctx); err != nil {
			return err
		}

		current, err := tx.LockUser(ctx, p.ID)
		if err != nil {
			return err
		}
		if !current.Active {
			return &users.Error{Code: "account_disabled"}
		}

		domains, err := tx.Domains(ctx)
		if err != nil {
			return err
		}

		email, err := emailAddress(p.Email)
		if err != nil {
			return err
		}
		if len(domains) == 0 || !strings.HasSuffix(email, "@"+domains[0]) {
			return &users.Error{Code: "not_student_domain"}
		}

		_, err = tx.StudentGroup(ctx, p.ID)
		if err == nil {
			return &users.Error{Code: "student_exists"}
		}
		if !errors.Is(err, users.ErrMissing) {
			return err
		}

		return tx.Enroll(ctx, p.ID, group)
	})
	if err != nil {
		return users.Enrollment{}, fmt.Errorf("enroll student: %w", err)
	}

	slog.Info("group_selected", "user_id", p.ID, "group_id", group, "success", true)
	return result, nil
}
