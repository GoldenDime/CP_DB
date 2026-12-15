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
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

var validName = regexp.MustCompile(`^[А-Яа-яЁёA-Za-z -]{2,150}$`)

var digits = regexp.MustCompile(`^[0-9]{6}$`)

func emailAddress(in string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(in))
	address, err := mail.ParseAddress(email)
	if err != nil || len(email) > 255 || address.Address != email || strings.ContainsAny(email, "\r\n\x00") || strings.Contains(email, "\"") {
		return "", users.Invalid("email")
	}

	return email, nil
}

func nameValue(in string) (string, error) {
	name := strings.TrimSpace(in)
	if !validName.MatchString(name) || strings.Trim(name, " -") == "" {
		return "", users.Invalid("full_name")
	}

	return name, nil
}

func validPassword(p string) bool { return utf8.RuneCountInString(p) >= 8 && len(p) <= 1024 }

// HashPassword создаёт хеш Argon2id с индивидуальной случайной солью.
func HashPassword(password string) (string, error) {
	if !validPassword(password) {
		return "", users.Invalid("password")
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

func (s *Service) passwordMatches(ctx context.Context, hash, password string) (bool, error) {
	release, err := s.acquireHash(ctx)
	if err != nil {
		return false, err
	}

	defer release()

	return matches(hash, password), nil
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

func codeMAC(secret string, key users.CodeKey, code string) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(key.Email + "\x00" + key.Purpose + "\x00" + code))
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
	return hex.EncodeToString(codeMAC(s.cfg.OTPSecret, users.CodeKey{Email: email, Purpose: "log"}, ""))
}

// Temporary возвращает пароль для однократной выдачи и хеш для хранения в users.
func (s *Service) Temporary(ctx context.Context) (string, string, error) {
	p, err := randomToken(18)
	if err != nil {
		return "", "", err
	}

	h, err := s.hash(ctx, p)
	return p, h, err
}
