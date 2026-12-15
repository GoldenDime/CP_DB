package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Login проверяет пароль и возвращает сессию. Для первого входа она даёт
// доступ только к смене временного пароля, подтверждению согласия и выходу.
func (s *Service) Login(ctx context.Context, in users.Credentials, ip string) (users.Session, error) {
	var response users.Session

	email, err := emailAddress(in.Email)
	if err != nil {
		return response, err
	}
	if in.Password == "" || len(in.Password) > 1024 {
		return response, users.Invalid("password")
	}

	key := s.emailKey(email)
	if err = s.limiter.blocked(s.now(), key, ip); err != nil {
		return response, err
	}

	found, err := s.repo.FindUser(ctx, email)
	if err != nil && !errors.Is(err, users.ErrMissing) {
		return response, err
	}
	if errors.Is(err, users.ErrMissing) {
		// Запускаем Argon2id и для незнакомого адреса, чтобы время проверки не выдавало его наличие.
		found.Hash = dummyPasswordHash
	}

	ok, err := s.passwordMatches(ctx, found.Hash, in.Password)
	if err != nil {
		return response, err
	}
	if !ok || found.ID == 0 {
		slog.Info("login", "email_hash", key, "success", false)
		return response, s.limiter.failed(s.now(), key, ip, s.cfg.LoginLock)
	}

	// Дорогая проверка пароля идёт до блокировки. Под ней повторно сверяем хеш
	// и активность, чтобы параллельный сброс или деактивация не оставили новую сессию.
	err = s.repo.Within(ctx, found.ID, func(ctx context.Context, tx Tx) error {
		current, err := tx.LockUser(ctx, found.ID)
		if err != nil {
			return err
		}

		if !current.Active {
			return &users.Error{Code: "account_disabled"}
		}
		if found.Hash != current.Hash {
			return &users.Error{Code: "invalid_credentials"}
		}

		response, err = s.newSession(ctx, tx, current)
		return err
	})

	slog.Info("login", "email_hash", key, "success", err == nil)
	if err != nil {
		return users.Session{}, fmt.Errorf("open session: %w", err)
	}

	s.limiter.success(key)
	return response, nil
}

const dummyPasswordHash = "$argon2id$v=19$m=65536,t=1,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
