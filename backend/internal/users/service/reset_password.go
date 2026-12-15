package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Reset меняет пароль и отзывает все сессии. После сброса нужен новый вход.
func (s *Service) Reset(ctx context.Context, in users.Reset) error {
	email, err := emailAddress(in.Email)
	if err != nil {
		return err
	}
	if !digits.MatchString(in.Code) {
		return users.Invalid("code")
	}
	if !validPassword(in.Password) {
		return users.Invalid("new_password")
	}

	hash, err := s.hash(ctx, in.Password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	var decline error
	key := users.CodeKey{Email: email, Purpose: users.PasswordResetCode}

	err = s.repo.Within(ctx, 0, func(ctx context.Context, tx Tx) error {
		var err error
		decline, err = s.verifyCode(ctx, tx, key, in.Code)
		if err != nil || decline != nil {
			return err
		}

		// Аккаунт мог стать недоступным после выдачи кода. Снаружи эти случаи
		// не отличаются от неверного кода, его погашение откатывается.
		user, err := tx.LockUserByEmail(ctx, email)
		if errors.Is(err, users.ErrMissing) {
			return &users.Error{Code: "code_invalid"}
		}
		if err != nil {
			return fmt.Errorf("lock user: %w", err)
		}
		if !user.Active || user.Pending {
			return &users.Error{Code: "code_invalid"}
		}

		if err := tx.SetActor(ctx, user.ID); err != nil {
			return fmt.Errorf("set audit actor: %w", err)
		}
		if err := tx.SetPassword(ctx, user.ID, hash); err != nil {
			return fmt.Errorf("set password: %w", err)
		}

		return tx.Revoke(ctx, user.ID)
	})
	if err != nil {
		return fmt.Errorf("reset password: %w", err)
	}

	slog.Info("code_entered", "email_hash", s.emailKey(email), "purpose", key.Purpose, "success", decline == nil)
	return decline
}
