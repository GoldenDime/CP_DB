package service

import (
	"sync"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

const (
	maxEmailFailures = 5
	maxIPFailures    = 30
)

type counter struct {
	n     int
	until time.Time
}

// Ограничение входа действует в процессе API. Лимиты на ввод кодов хранятся отдельно в БД.
type loginLimiter struct {
	mu        sync.Mutex
	items     map[string]counter
	nextSweep time.Time
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{items: map[string]counter{}} }

func (l *loginLimiter) read(now time.Time, key string) counter {
	if !now.Before(l.nextSweep) {
		for k, v := range l.items {
			if !now.Before(v.until) {
				delete(l.items, k)
			}
		}

		l.nextSweep = now.Add(time.Minute)
	}

	v := l.items[key]
	if !now.Before(v.until) {
		return counter{}
	}

	return v
}

func (l *loginLimiter) blocked(now time.Time, email, ip string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if v := l.read(now, email); v.n >= maxEmailFailures {
		return users.Retry("login_locked", v.until.Sub(now))
	}
	if v := l.read(now, ip); v.n >= maxIPFailures {
		return users.Retry("rate_limited", v.until.Sub(now))
	}

	return nil
}

func (l *loginLimiter) failed(now time.Time, email, ip string, lock time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	e := l.read(now, email)
	if e.n >= maxEmailFailures {
		return users.Retry("login_locked", e.until.Sub(now))
	}

	e.n++
	e.until = now.Add(lock)
	l.items[email] = e
	p := l.read(now, ip)
	if p.n == 0 {
		p.until = now.Add(time.Hour)
	}

	p.n++
	l.items[ip] = p
	if e.n >= maxEmailFailures {
		return users.Retry("login_locked", lock)
	}
	if p.n >= maxIPFailures {
		return users.Retry("rate_limited", p.until.Sub(now))
	}

	return &users.Error{Code: "invalid_credentials"}
}

func (l *loginLimiter) success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.items, key)
}
