package service

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Register погашает код, сохраняет согласие, создаёт пользователя и открывает сессию.
// При конфликте почты все записи откатываются вместе с погашением кода.
func (s *Service) Register(ctx context.Context, in users.Registration) (users.Session, error) {
	email, err := emailAddress(in.Email)
	if err != nil {
		return users.Session{}, err
	}

	name, err := nameValue(in.FullName)
	if err != nil {
		return users.Session{}, err
	}
	if !digits.MatchString(in.Code) {
		return users.Session{}, users.Invalid("code")
	}

	if err := s.checkConsent(in.Consent, in.Version); err != nil {
		return users.Session{}, err
	}

	hash, err := s.hash(ctx, in.Password)
	if err != nil {
		return users.Session{}, fmt.Errorf("hash password: %w", err)
	}

	key := users.CodeKey{Email: email, Purpose: users.RegistrationCode}
	var session users.Session
	var decline error
	var userID int64
	err = s.repo.Within(ctx, 0, func(ctx context.Context, tx Tx) error {
		if err := emailAllowed(ctx, tx, email); err != nil {
			return err
		}

		var err error
		decline, err = s.verifyCode(ctx, tx, key, in.Code)
		if err != nil || decline != nil {
			return err
		}

		userID, err = tx.InsertUser(ctx, NewUser{
			Email: email, PasswordHash: hash, FullName: name,
			ConsentVersion: in.Version, ConsentAt: s.now(),
		})
		if err != nil {
			return fmt.Errorf("create user: %w", err)
		}

		session, err = s.newSession(ctx, tx, users.User{ID: userID})
		return err
	})
	if err != nil {
		return users.Session{}, fmt.Errorf("register: %w", err)
	}

	slog.Info("code_entered", "email_hash", s.emailKey(email), "purpose", key.Purpose, "success", decline == nil)
	if decline != nil {
		return users.Session{}, decline
	}

	slog.Info("user_created", "user_id", userID, "success", true)
	return session, nil
}
