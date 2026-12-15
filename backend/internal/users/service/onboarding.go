package service

import (
	"context"
	"fmt"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Onboard меняет временный пароль, сохраняет согласие и заменяет все
// ограниченные сессии одной полноценной. Требуется действующая сессия.
func (s *Service) Onboard(ctx context.Context, id int64, token string, in users.Onboarding) (users.Session, error) {
	var response users.Session

	if err := s.checkConsent(in.Consent, in.Version); err != nil {
		return response, err
	}
	if !validPassword(in.Password) {
		return response, users.Invalid("new_password")
	}

	original, err := s.repo.UserByID(ctx, id)
	if err != nil {
		return response, err
	}
	if !original.Pending {
		return response, &users.Error{Code: "onboarding_completed"}
	}

	same, err := s.passwordMatches(ctx, original.Hash, in.Password)
	if err != nil {
		return response, err
	}
	if same {
		return response, users.Invalid("new_password")
	}

	hash, err := s.hash(ctx, in.Password)
	if err != nil {
		return response, err
	}

	err = s.repo.Within(ctx, id, func(ctx context.Context, tx Tx) error {
		current, err := tx.LockUser(ctx, id)
		if err != nil {
			return err
		}

		if !current.Active {
			return &users.Error{Code: "account_disabled"}
		}
		if current.Hash != original.Hash {
			return &users.Error{Code: "session_expired"}
		}
		if !current.Pending {
			return &users.Error{Code: "onboarding_completed"}
		}

		// В ожидании блокировки пользователь мог выйти или получить новый пароль.
		valid, err := tx.ValidSession(ctx, id, digest(token), s.now())
		if err != nil {
			return err
		}
		if !valid {
			return &users.Error{Code: "session_expired"}
		}

		if err = tx.SetOnboarding(ctx, FirstLogin{
			UserID:         id,
			PasswordHash:   hash,
			ConsentVersion: in.Version,
			ConsentAt:      s.now(),
		}); err != nil {
			return err
		}
		if err = tx.Revoke(ctx, id); err != nil {
			return err
		}

		current.Pending = false
		response, err = s.newSession(ctx, tx, current)
		return err
	})
	if err != nil {
		return users.Session{}, fmt.Errorf("finish onboarding: %w", err)
	}

	return response, nil
}
