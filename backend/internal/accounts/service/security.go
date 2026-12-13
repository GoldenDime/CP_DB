package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	"golang.org/x/crypto/argon2"
)

var validName = regexp.MustCompile(`^[А-Яа-яЁёA-Za-z -]{2,150}$`)
var digits = regexp.MustCompile(`^[0-9]{6}$`)

func emailAddress(in string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(in))
	address, err := mail.ParseAddress(email)
	if err != nil || len(email) > 255 || address.Address != email || strings.ContainsAny(email, "\r\n\x00") || strings.Contains(email, "\"") {
		return "", a.Invalid("email")
	}
	return email, nil
}
func nameValue(in string) (string, error) {
	name := strings.TrimSpace(in)
	if !validName.MatchString(name) || strings.Trim(name, " -") == "" {
		return "", a.Invalid("full_name")
	}
	return name, nil
}
func validPassword(p string) bool { return utf8.RuneCountInString(p) >= 8 && len(p) <= 1024 }

func HashPassword(password string) (string, error) {
	if !validPassword(password) {
		return "", a.Invalid("password")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	k := argon2.IDKey([]byte(password), salt, 1, 64*1024, 4, 32)
	return "$argon2id$v=19$m=65536,t=1,p=4$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(k), nil
}
func matches(hash, password string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" || parts[3] != "m=65536,t=1,p=4" {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) != 32 {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, 1, 64*1024, 4, 32)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}
func (s *Service) acquireHash(ctx context.Context) (func(), error) {
	select {
	case s.passwordSlots <- struct{}{}:
		return func() { <-s.passwordSlots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (s *Service) hash(ctx context.Context, password string) (string, error) {
	release, err := s.acquireHash(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	return HashPassword(password)
}
func randomToken(n int) (string, error) {
	v := make([]byte, n)
	if _, err := rand.Read(v); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(v), nil
}
func codeMac(key, email, purpose, code string) []byte {
	h := hmac.New(sha256.New, []byte(key))
	h.Write([]byte(email + "\x00" + purpose + "\x00" + code))
	return h.Sum(nil)
}
func randomCode() (string, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", v), nil
}
func (s *Service) emailKey(email string) string {
	return hex.EncodeToString(codeMac(s.cfg.OTPSecret, email, "log", ""))
}

type counter struct {
	n     int
	until time.Time
}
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
	if v := l.read(now, email); v.n >= 5 {
		return a.Retry("login_locked", v.until.Sub(now))
	}
	if v := l.read(now, ip); v.n >= 30 {
		return a.Retry("rate_limited", v.until.Sub(now))
	}
	return nil
}
func (l *loginLimiter) failed(now time.Time, email, ip string, lock time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.read(now, email)
	if e.n >= 5 {
		return a.Retry("login_locked", e.until.Sub(now))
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
	if e.n >= 5 {
		return a.Retry("login_locked", lock)
	}
	if p.n >= 30 {
		return a.Retry("rate_limited", p.until.Sub(now))
	}
	return a.Fail(401, "invalid_credentials")
}
func (l *loginLimiter) success(key string) { l.mu.Lock(); defer l.mu.Unlock(); delete(l.items, key) }
func (s *Service) Temporary(ctx context.Context) (string, string, error) {
	p, err := randomToken(18)
	if err != nil {
		return "", "", err
	}
	h, err := s.hash(ctx, p)
	return p, h, err
}
