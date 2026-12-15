// Package service реализует вход, регистрацию и изменение профиля.
package service

import (
	"sync"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

type Service struct {
	repo          Repository
	mailer        Mailer
	cfg           users.Config
	now           func() time.Time
	limiter       *loginLimiter
	mailMu        sync.Mutex
	mailFailures  int
	mailRetry     time.Time
	passwordSlots chan struct{}
}

// New настраивает сроки жизни сессий, согласие и защиту от перебора паролей.
func New(repo Repository, mailer Mailer, cfg users.Config) *Service {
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

	// Одна проверка Argon2id занимает 64 МиБ. Ограничиваем расход памяти на параллельных входах.
	return &Service{
		repo:          repo,
		mailer:        mailer,
		cfg:           cfg,
		now:           time.Now,
		limiter:       newLoginLimiter(),
		passwordSlots: make(chan struct{}, 2),
	}
}
