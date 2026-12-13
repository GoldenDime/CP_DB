package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"time"

	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
)

func digest(token string) []byte {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return nil
	}
	h := sha256.Sum256(raw)
	return h[:]
}
func (s *Service) newSession(ctx context.Context, tx Tx, id int64, onboarding bool) (a.Session, error) {
	token, err := randomToken(32)
	if err != nil {
		return a.Session{}, err
	}
	now := s.now().UTC()
	res := a.Session{Token: token, ExpiresAt: now.Add(s.cfg.SessionTTL), Onboarding: onboarding}
	return res, tx.AddSession(ctx, id, digest(token), now, res.ExpiresAt)
}
func (s *Service) Authenticate(ctx context.Context, token string) (a.SessionState, error) {
	key := digest(token)
	if key == nil {
		return a.SessionState{}, a.Fail(401, "unauthenticated")
	}
	state, err := s.repo.Session(ctx, key)
	now := s.now()
	if errors.Is(err, a.ErrMissing) || err == nil && !now.Before(state.Expires) {
		return state, a.Fail(401, "session_expired")
	}
	if err != nil {
		return state, err
	}
	if !state.Active {
		return state, a.Fail(403, "account_disabled")
	}
	if now.Sub(state.LastSeen) > time.Hour {
		err = s.repo.Touch(ctx, key, now, now.Add(s.cfg.SessionTTL))
	}
	return state, err
}

func (s *Service) Login(ctx context.Context, in a.Credentials, ip string) (a.Session, error) {
	var response a.Session
	email, err := emailAddress(in.Email)
	if err != nil {
		return response, err
	}
	if in.Password == "" || len(in.Password) > 1024 {
		return response, a.Invalid("password")
	}
	key := s.emailKey(email)
	if err = s.limiter.blocked(s.now(), key, ip); err != nil {
		return response, err
	}
	found, err := s.repo.FindAccount(ctx, email)
	if err != nil && !errors.Is(err, a.ErrMissing) {
		return response, err
	}
	if errors.Is(err, a.ErrMissing) {
		found.Hash = dummyPasswordHash
	}
	release, err := s.acquireHash(ctx)
	if err != nil {
		return response, err
	}
	ok := matches(found.Hash, in.Password)
	release()
	if !ok || found.ID == 0 {
		slog.Info("login", "email_hash", key, "success", false)
		return response, s.limiter.failed(s.now(), key, ip, s.cfg.LoginLock)
	}
	err = s.repo.Within(ctx, found.ID, func(tx Tx) error {
		current, err := tx.LockAccount(ctx, found.ID)
		if err != nil {
			return err
		}
		if !current.Active {
			return a.Fail(403, "account_disabled")
		}
		if found.Hash != current.Hash {
			return a.Fail(401, "invalid_credentials")
		}
		response, err = s.newSession(ctx, tx, current.ID, current.Pending)
		return err
	})
	if err == nil {
		s.limiter.success(key)
	}
	slog.Info("login", "email_hash", key, "success", err == nil)
	return response, err
}

const dummyPasswordHash = "$argon2id$v=19$m=65536,t=1,p=4$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func (s *Service) Logout(ctx context.Context, token string) error {
	return s.repo.Logout(ctx, digest(token))
}
func (s *Service) Onboard(ctx context.Context, id int64, token string, in a.Onboarding) (a.Session, error) {
	var response a.Session
	if err := s.checkConsent(in.Consent, in.Version); err != nil {
		return response, err
	}
	if !validPassword(in.Password) {
		return response, a.Invalid("new_password")
	}
	original, err := s.repo.AccountByID(ctx, id)
	if err != nil {
		return response, err
	}
	if !original.Pending {
		return response, a.Fail(409, "onboarding_completed")
	}
	release, err := s.acquireHash(ctx)
	if err != nil {
		return response, err
	}
	same := matches(original.Hash, in.Password)
	release()
	if same {
		return response, a.Invalid("new_password")
	}
	hash, err := s.hash(ctx, in.Password)
	if err != nil {
		return response, err
	}
	err = s.repo.Within(ctx, id, func(tx Tx) error {
		current, err := tx.LockAccount(ctx, id)
		if err != nil {
			return err
		}
		if !current.Active {
			return a.Fail(403, "account_disabled")
		}
		if current.Hash != original.Hash {
			return a.Fail(401, "session_expired")
		}
		if !current.Pending {
			return a.Fail(409, "onboarding_completed")
		}
		valid, err := tx.ValidSession(ctx, id, digest(token), s.now())
		if err != nil {
			return err
		}
		if !valid {
			return a.Fail(401, "session_expired")
		}
		if err = tx.SetOnboarding(ctx, id, hash, in.Version, s.now()); err != nil {
			return err
		}
		if err = tx.Revoke(ctx, id); err != nil {
			return err
		}
		response, err = s.newSession(ctx, tx, id, false)
		return err
	})
	return response, err
}
func (s *Service) Faculties(ctx context.Context) ([]a.Faculty, error) { return s.repo.Faculties(ctx) }
func (s *Service) Groups(ctx context.Context, faculty, course int) ([]a.Group, error) {
	if faculty < 0 || course < 0 || course > 6 {
		return nil, a.Invalid("group_filter")
	}
	return s.repo.Groups(ctx, faculty, course)
}
func (s *Service) Enroll(ctx context.Context, p a.Profile, group int) (a.Enrollment, error) {
	result := a.Enrollment{StudentID: p.ID, GroupID: group}
	if group <= 0 {
		return result, a.Invalid("group_id")
	}
	err := s.repo.Within(ctx, p.ID, func(tx Tx) error {
		if err := tx.LockRoster(ctx); err != nil {
			return err
		}
		current, err := tx.LockAccount(ctx, p.ID)
		if err != nil {
			return err
		}
		if !current.Active {
			return a.Fail(403, "account_disabled")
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
			return a.Fail(403, "not_student_domain")
		}
		_, err = tx.StudentGroup(ctx, p.ID)
		if err == nil {
			return a.Fail(409, "student_exists")
		}
		if !errors.Is(err, a.ErrMissing) {
			return err
		}
		return tx.Enroll(ctx, p.ID, group)
	})
	if err == nil {
		slog.Info("group_selected", "user_id", p.ID, "group_id", group, "success", true)
	}
	return result, err
}
