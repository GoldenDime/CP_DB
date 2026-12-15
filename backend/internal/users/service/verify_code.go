package service

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

const maxCodeFailures = 5

// Отказ возвращаем клиенту после COMMIT. Если вернуть его как ошибку транзакции,
// откат сотрёт счётчик неверных попыток. Ошибки записи всегда требуют отката.
func (s *Service) verifyCode(ctx context.Context, tx codeStore, key users.CodeKey, input string) (decline, txErr error) {
	code, err := tx.LockCode(ctx, key)
	if errors.Is(err, users.ErrMissing) {
		return &users.Error{Code: "code_invalid"}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock code: %w", err)
	}

	now := s.now()
	if code.WindowEnd != nil && now.Before(*code.WindowEnd) && code.WindowFailures >= maxCodeFailures {
		return users.Retry("code_attempts_exceeded", code.WindowEnd.Sub(now)), nil
	}
	if code.Consumed != nil || !now.Before(code.Expires) {
		return &users.Error{Code: "code_invalid"}, nil
	}
	if code.Failures >= maxCodeFailures {
		return users.Retry("code_attempts_exceeded", code.Expires.Sub(now)), nil
	}

	if hmac.Equal(code.MAC, codeMAC(s.cfg.OTPSecret, key, input)) {
		if err := tx.Consume(ctx, key, now); err != nil {
			return nil, fmt.Errorf("consume code: %w", err)
		}
		return nil, nil
	}

	// Окно привязано к первой ошибке по паре (почта, назначение).
	// Переотправка кода не сдвигает границу и не даёт ещё пять попыток.
	if code.WindowEnd == nil || !now.Before(*code.WindowEnd) {
		minutes, err := tx.CodeMinutes(ctx)
		if err != nil {
			return nil, fmt.Errorf("read failure window: %w", err)
		}

		end := now.Add(time.Duration(minutes) * time.Minute)
		code.WindowStart = &now
		code.WindowEnd = &end
		code.WindowFailures = 0
	}

	code.WindowFailures++
	code.Failures++
	if err := tx.RecordFailure(ctx, key, code); err != nil {
		return nil, fmt.Errorf("record failed attempt: %w", err)
	}
	if code.WindowFailures >= maxCodeFailures || code.Failures >= maxCodeFailures {
		return users.Retry("code_attempts_exceeded", code.WindowEnd.Sub(now)), nil
	}

	return &users.Error{Code: "code_invalid"}, nil
}
