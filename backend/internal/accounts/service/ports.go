package service

import (
	"context"
	"sync"
	"time"

	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
)

type Tx interface {
	Domains(context.Context) ([]string, error)
	CodeMinutes(context.Context) (int, error)
	FindAccount(context.Context, string) (a.Account, error)
	LockAccount(context.Context, int64) (a.Account, error)
	LockAccountByEmail(context.Context, string) (a.Account, error)
	LockCode(context.Context, string, string) (a.Code, error)
	CreateCode(context.Context, string, string, a.Code) (bool, error)
	Reissue(context.Context, string, string, a.Code) error
	RecordFailure(context.Context, string, string, a.Code) error
	Consume(context.Context, string, string, time.Time) error
	InsertUser(context.Context, string, string, string, string, time.Time) (int64, error)
	SetActor(context.Context, int64) error
	SetPassword(context.Context, int64, string) error
	SetOnboarding(context.Context, int64, string, string, time.Time) error
	Revoke(context.Context, int64) error
	ValidSession(context.Context, int64, []byte, time.Time) (bool, error)
	AddSession(context.Context, int64, []byte, time.Time, time.Time) error
	LockRoster(context.Context) error
	StudentGroup(context.Context, int64) (int, error)
	Enroll(context.Context, int64, int) error
}

type Repository interface {
	Within(context.Context, int64, func(Tx) error) error
	FindAccount(context.Context, string) (a.Account, error)
	AccountByID(context.Context, int64) (a.Account, error)
	Session(context.Context, []byte) (a.SessionState, error)
	Touch(context.Context, []byte, time.Time, time.Time) error
	Logout(context.Context, []byte) error
	Faculties(context.Context) ([]a.Faculty, error)
	Groups(context.Context, int, int) ([]a.Group, error)
}
type Mailer interface {
	Send(context.Context, string, string, string, int) error
}

type Service struct {
	repo          Repository
	mailer        Mailer
	cfg           a.Config
	now           func() time.Time
	limiter       *loginLimiter
	mailMu        sync.Mutex
	mailFailures  int
	mailRetry     time.Time
	passwordSlots chan struct{}
}

func New(repo Repository, mailer Mailer, cfg a.Config) *Service {
	if cfg.SessionTTL == 0 {
		cfg.SessionTTL = 14 * 24 * time.Hour
	}
	if cfg.LoginLock == 0 {
		cfg.LoginLock = 15 * time.Minute
	}
	if cfg.ConsentVersion == "" {
		cfg.ConsentVersion = "1"
	}
	if cfg.ConsentText == "" {
		cfg.ConsentText = "Я соглашаюсь на обработку ФИО, адреса электронной почты и группы в системе «Баллы МАИ» для учёта посещаемости, баллов и заказов."
	}
	return &Service{repo: repo, mailer: mailer, cfg: cfg, now: time.Now, limiter: newLoginLimiter(), passwordSlots: make(chan struct{}, 2)}
}
func (s *Service) Consent() a.Consent {
	return a.Consent{Version: s.cfg.ConsentVersion, Text: s.cfg.ConsentText}
}
func (s *Service) checkConsent(accepted bool, version string) error {
	if !accepted {
		return a.Fail(422, "consent_required")
	}
	if version != s.cfg.ConsentVersion {
		return &a.Error{Status: 409, Code: "consent_version_changed", Details: map[string]any{"current_version": s.cfg.ConsentVersion}}
	}
	return nil
}

func (s *Service) mailAvailable() bool {
	s.mailMu.Lock()
	defer s.mailMu.Unlock()
	return !s.now().Before(s.mailRetry)
}
func (s *Service) mailResult(success bool) {
	s.mailMu.Lock()
	defer s.mailMu.Unlock()
	if success {
		s.mailFailures = 0
		s.mailRetry = time.Time{}
		return
	}
	s.mailFailures++
	if s.mailFailures >= 3 {
		s.mailRetry = s.now().Add(time.Minute)
	}
}
