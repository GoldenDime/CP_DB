package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

const resendInterval = time.Minute

// RequestCode выпускает код и сообщает момент следующего запроса.
// Для восстановления пароля ответ не раскрывает, зарегистрирован ли адрес.
func (s *Service) RequestCode(ctx context.Context, purpose string, in users.CodeRequest) (users.Sent, error) {
	email, err := emailAddress(in.Email)
	if err != nil {
		return users.Sent{}, err
	}
	if purpose == users.RegistrationCode && !in.Consent {
		return users.Sent{}, &users.Error{Code: "consent_required"}
	}
	if !s.mailAvailable() {
		return users.Sent{}, &users.Error{Code: "mail_unavailable"}
	}

	code, err := randomCode()
	if err != nil {
		return users.Sent{}, fmt.Errorf("generate code: %w", err)
	}

	key := users.CodeKey{Email: email, Purpose: purpose}
	mac := codeMAC(s.cfg.OTPSecret, key, code)

	var result issuance
	err = s.repo.Within(ctx, 0, func(ctx context.Context, tx Tx) error {
		// При повторе транзакции заново проверяем доступность адреса и интервал выдачи.
		var err error
		result, err = s.issueCode(ctx, tx, key, mac)
		return err
	})
	if err != nil {
		return users.Sent{}, fmt.Errorf("issue code: %w", err)
	}

	sent := users.Sent{NextRetry: result.nextRetry.UTC()}
	if !result.send {
		return sent, nil
	}

	// Письмо нельзя откатить. Отправляем его только после COMMIT, один раз.
	// Если SMTP недоступен, интервал до следующей попытки всё равно остаётся в БД.
	err = s.mailer.Send(ctx, email, purpose, code, result.minutes)
	s.mailResult(err == nil)
	slog.Info("code_sent", "email_hash", s.emailKey(email), "purpose", purpose, "success", err == nil)
	if err != nil && purpose == users.RegistrationCode {
		return sent, fmt.Errorf("%w: %w", &users.Error{Code: "mail_unavailable"}, err)
	}

	return sent, nil
}

type issuance struct {
	nextRetry time.Time
	minutes   int
	send      bool
}

func (s *Service) issueCode(ctx context.Context, tx Tx, key users.CodeKey, mac []byte) (issuance, error) {
	neutral := issuance{nextRetry: s.now().Add(resendInterval)}
	user, err := tx.FindUser(ctx, key.Email)
	if err != nil && !errors.Is(err, users.ErrMissing) {
		return issuance{}, fmt.Errorf("find user: %w", err)
	}

	switch key.Purpose {
	case users.RegistrationCode:
		if err := emailAllowed(ctx, tx, key.Email); err != nil {
			return issuance{}, err
		}
		if user.ID != 0 {
			return issuance{}, &users.Error{Code: "email_taken"}
		}

	case users.PasswordResetCode:
		if !user.Active || user.Pending {
			return neutral, nil
		}

	default:
		return issuance{}, users.Invalid("purpose")
	}

	minutes, err := tx.CodeMinutes(ctx)
	if err != nil {
		return issuance{}, fmt.Errorf("read code lifetime: %w", err)
	}

	lifetime := time.Duration(minutes) * time.Minute
	now := s.now()
	code := users.Code{MAC: mac, Issued: now, Expires: now.Add(lifetime)}
	created, err := tx.CreateCode(ctx, key, code)
	if err != nil {
		return issuance{}, fmt.Errorf("insert code: %w", err)
	}
	if !created {
		current, err := tx.LockCode(ctx, key)
		if err != nil {
			return issuance{}, fmt.Errorf("lock code: %w", err)
		}

		// Конкурирующий запрос мог удерживать строку. Считаем интервал после ожидания.
		now = s.now()
		next := current.Issued.Add(resendInterval)
		if now.Before(next) {
			if key.Purpose == users.PasswordResetCode {
				return neutral, nil
			}
			return issuance{}, users.Retry("code_resend_too_soon", next.Sub(now))
		}

		code.Issued = now
		code.Expires = now.Add(lifetime)
		if err := tx.Reissue(ctx, key, code); err != nil {
			return issuance{}, fmt.Errorf("reissue code: %w", err)
		}
	}

	return issuance{nextRetry: now.Add(resendInterval), minutes: minutes, send: true}, nil
}

func emailAllowed(ctx context.Context, tx userStore, email string) error {
	domains, err := tx.Domains(ctx)
	if err != nil {
		return fmt.Errorf("read email domains: %w", err)
	}

	_, domain, _ := strings.Cut(email, "@")
	if !slices.Contains(domains, domain) {
		return &users.Error{Code: "email_domain_not_allowed"}
	}

	return nil
}
