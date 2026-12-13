package service

import (
	"context"
	"crypto/hmac"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
)

func emailAllowed(ctx context.Context, tx Tx, email string) error {
	domains, err := tx.Domains(ctx)
	if err != nil {
		return err
	}
	_, domain, _ := strings.Cut(email, "@")
	if !slices.Contains(domains, domain) {
		return a.Fail(422, "email_domain_not_allowed")
	}
	return nil
}

func (s *Service) RequestCode(ctx context.Context, purpose string, in a.CodeRequest) (a.Sent, error) {
	var sent a.Sent
	email, err := emailAddress(in.Email)
	if err != nil {
		return sent, err
	}
	if purpose == "registration" && !in.Consent {
		return sent, a.Fail(422, "consent_required")
	}
	if !s.mailAvailable() {
		return sent, a.Fail(503, "mail_unavailable")
	}
	code, err := randomCode()
	if err != nil {
		return sent, err
	}
	var minutes int
	var notify bool
	err = s.repo.Within(ctx, 0, func(tx Tx) error {
		notify = false
		sent.NextRetry = s.now().Add(time.Minute).UTC()
		user, err := tx.FindAccount(ctx, email)
		if err != nil && !errors.Is(err, a.ErrMissing) {
			return err
		}
		if purpose == "registration" {
			if err := emailAllowed(ctx, tx, email); err != nil {
				return err
			}
			if user.ID != 0 {
				return a.Fail(409, "email_taken")
			}
		} else if !user.Active || user.Pending {
			return nil
		}
		minutes, err = tx.CodeMinutes(ctx)
		if err != nil {
			return err
		}
		now := s.now()
		v := a.Code{Mac: codeMac(s.cfg.OTPSecret, email, purpose, code), Issued: now, Expires: now.Add(time.Duration(minutes) * time.Minute)}
		created, err := tx.CreateCode(ctx, email, purpose, v)
		if err != nil {
			return err
		}
		if !created {
			old, err := tx.LockCode(ctx, email, purpose)
			if err != nil {
				return err
			}
			now = s.now()
			if now.Before(old.Issued.Add(time.Minute)) {
				if purpose == "password_reset" {
					return nil
				}
				return a.Retry("code_resend_too_soon", old.Issued.Add(time.Minute).Sub(now))
			}
			v.Issued = now
			v.Expires = now.Add(time.Duration(minutes) * time.Minute)
			if err = tx.Reissue(ctx, email, purpose, v); err != nil {
				return err
			}
		}
		notify = true
		sent.NextRetry = now.Add(time.Minute).UTC()
		return nil
	})
	if err != nil {
		return sent, err
	}
	if notify {
		err = s.mailer.Send(ctx, email, purpose, code, minutes)
		s.mailResult(err == nil)
		slog.Info("code_sent", "email_hash", s.emailKey(email), "purpose", purpose, "success", err == nil)
		if err != nil && purpose == "registration" {
			return sent, a.Fail(503, "mail_unavailable")
		}
	}
	return sent, nil
}

// decline is delivered after commit so that failed attempts consume their budget.
func (s *Service) verifyCode(ctx context.Context, tx Tx, email, purpose, code string) (decline, errorDB error) {
	v, err := tx.LockCode(ctx, email, purpose)
	if errors.Is(err, a.ErrMissing) {
		return a.Fail(422, "code_invalid"), nil
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if v.WindowEnd != nil && now.Before(*v.WindowEnd) && v.WindowFailures >= 5 {
		return a.Retry("code_attempts_exceeded", v.WindowEnd.Sub(now)), nil
	}
	if v.Consumed != nil || !now.Before(v.Expires) {
		return a.Fail(422, "code_invalid"), nil
	}
	if v.Failures >= 5 {
		return a.Retry("code_attempts_exceeded", v.Expires.Sub(now)), nil
	}
	if !hmac.Equal(v.Mac, codeMac(s.cfg.OTPSecret, email, purpose, code)) {
		if v.WindowEnd == nil || !now.Before(*v.WindowEnd) {
			n, err := tx.CodeMinutes(ctx)
			if err != nil {
				return nil, err
			}
			end := now.Add(time.Duration(n) * time.Minute)
			v.WindowStart = &now
			v.WindowEnd = &end
			v.WindowFailures = 0
		}
		v.WindowFailures++
		v.Failures++
		if err := tx.RecordFailure(ctx, email, purpose, v); err != nil {
			return nil, err
		}
		if v.WindowFailures >= 5 || v.Failures >= 5 {
			return a.Retry("code_attempts_exceeded", v.WindowEnd.Sub(now)), nil
		}
		return a.Fail(422, "code_invalid"), nil
	}
	return nil, tx.Consume(ctx, email, purpose, now)
}

func (s *Service) Register(ctx context.Context, in a.Registration) (a.Session, error) {
	var response a.Session
	email, err := emailAddress(in.Email)
	if err != nil {
		return response, err
	}
	name, err := nameValue(in.FullName)
	if err != nil {
		return response, err
	}
	if !digits.MatchString(in.Code) {
		return response, a.Invalid("code")
	}
	if err = s.checkConsent(in.Consent, in.Version); err != nil {
		return response, err
	}
	hash, err := s.hash(ctx, in.Password)
	if err != nil {
		return response, err
	}
	var decline error
	var id int64
	err = s.repo.Within(ctx, 0, func(tx Tx) error {
		if err := emailAllowed(ctx, tx, email); err != nil {
			return err
		}
		var err error
		decline, err = s.verifyCode(ctx, tx, email, "registration", in.Code)
		if err != nil || decline != nil {
			return err
		}
		id, err = tx.InsertUser(ctx, email, hash, name, in.Version, s.now())
		if err != nil {
			return err
		}
		response, err = s.newSession(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return response, err
	}
	slog.Info("code_entered", "email_hash", s.emailKey(email), "purpose", "registration", "success", decline == nil)
	if decline != nil {
		return response, decline
	}
	slog.Info("user_created", "user_id", id, "success", true)
	return response, nil
}
func (s *Service) Reset(ctx context.Context, in a.Reset) error {
	email, err := emailAddress(in.Email)
	if err != nil {
		return err
	}
	if !digits.MatchString(in.Code) {
		return a.Invalid("code")
	}
	if !validPassword(in.Password) {
		return a.Invalid("new_password")
	}
	hash, err := s.hash(ctx, in.Password)
	if err != nil {
		return err
	}
	var decline error
	err = s.repo.Within(ctx, 0, func(tx Tx) error {
		var err error
		decline, err = s.verifyCode(ctx, tx, email, "password_reset", in.Code)
		if err != nil || decline != nil {
			return err
		}
		u, err := tx.LockAccountByEmail(ctx, email)
		if errors.Is(err, a.ErrMissing) || err == nil && (!u.Active || u.Pending) {
			return a.Fail(422, "code_invalid")
		}
		if err != nil {
			return err
		}
		if err = tx.SetActor(ctx, u.ID); err != nil {
			return err
		}
		if err = tx.SetPassword(ctx, u.ID, hash); err != nil {
			return err
		}
		return tx.Revoke(ctx, u.ID)
	})
	if err != nil {
		return err
	}
	slog.Info("code_entered", "email_hash", s.emailKey(email), "purpose", "password_reset", "success", decline == nil)
	return decline
}
