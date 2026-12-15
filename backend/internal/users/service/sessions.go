package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// В БД хранится SHA-256 случайных байтов. Принимаем только каноническую запись токена.
func digest(token string) []byte {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return nil
	}

	h := sha256.Sum256(raw)
	return h[:]
}

func (s *Service) newSession(ctx context.Context, tx sessionStore, user users.User) (users.Session, error) {
	token, err := randomToken(32)
	if err != nil {
		return users.Session{}, err
	}

	now := s.now().UTC()
	res := users.Session{Token: token, ExpiresAt: now.Add(s.cfg.SessionTTL), Onboarding: user.Pending}
	err = tx.AddSession(ctx, NewSession{
		UserID: user.ID, TokenHash: digest(token), CreatedAt: now, ExpiresAt: res.ExpiresAt,
	})
	if err != nil {
		return users.Session{}, fmt.Errorf("save session: %w", err)
	}

	return res, nil
}

// Authenticate читает профиль заново при каждом запросе, чтобы отзыв роли
// действовал сразу. Недействительные и просроченные сессии не продлеваются.
func (s *Service) Authenticate(ctx context.Context, token string) (users.SessionState, error) {
	key := digest(token)
	if key == nil {
		return users.SessionState{}, &users.Error{Code: "unauthenticated"}
	}

	state, err := s.repo.Session(ctx, key)
	now := s.now()
	if errors.Is(err, users.ErrMissing) || err == nil && !now.Before(state.Expires) {
		return state, &users.Error{Code: "session_expired"}
	}
	if err != nil {
		return state, err
	}
	if !state.Active {
		return state, &users.Error{Code: "account_disabled"}
	}

	// Ограничиваем частоту записи, когда из одного кабинета идут параллельные запросы.
	if now.Sub(state.LastSeen) > time.Hour {
		err = s.repo.Touch(ctx, key, now, now.Add(s.cfg.SessionTTL))
	}

	return state, err
}

// Logout завершает только переданную сессию.
func (s *Service) Logout(ctx context.Context, token string) error {
	return s.repo.Logout(ctx, digest(token))
}
