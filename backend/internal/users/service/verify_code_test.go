package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

type codeFixture struct {
	codeStore
	code     users.Code
	recorded bool
	consumed bool
	failure  error
}

func (f *codeFixture) LockCode(context.Context, users.CodeKey) (users.Code, error) {
	return f.code, nil
}

func (f *codeFixture) CodeMinutes(context.Context) (int, error) { return 15, nil }

func (f *codeFixture) Consume(context.Context, users.CodeKey, time.Time) error {
	f.consumed = true
	return nil
}

func (f *codeFixture) RecordFailure(_ context.Context, _ users.CodeKey, code users.Code) error {
	f.recorded = true
	f.code = code
	return f.failure
}

func TestBP18CodeExpiry(t *testing.T) {
	t.Parallel()

	expires := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := users.CodeKey{Email: "student@example.test", Purpose: users.RegistrationCode}
	for _, tc := range []struct {
		name   string
		offset time.Duration
		valid  bool
	}{
		{"before", -time.Microsecond, true},
		{"at", 0, false},
		{"after", time.Microsecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			svc := New(nil, nil, users.Config{OTPSecret: "test"})
			svc.now = func() time.Time { return expires.Add(tc.offset) }
			tx := &codeFixture{code: users.Code{
				Expires: expires,
				MAC:     codeMAC("test", key, "001234"),
			}}
			decline, err := svc.verifyCode(t.Context(), tx, key, "001234")
			if err != nil || tx.recorded || tx.consumed != tc.valid {
				t.Fatalf("failure=%t consumed=%t err=%v", tx.recorded, tx.consumed, err)
			}

			if tc.valid {
				if decline != nil {
					t.Fatal(decline)
				}
				return
			}

			decision, ok := errors.AsType[*users.Error](decline)
			if !ok || decision.Code != "code_invalid" {
				t.Fatalf("expected expired code, got %v", decline)
			}
		})
	}
}

func TestBP18CodeFailureWindow(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	svc := New(nil, nil, users.Config{})
	svc.now = func() time.Time { return now }
	key := users.CodeKey{Email: "student@example.test", Purpose: users.PasswordResetCode}
	tx := &codeFixture{code: users.Code{
		Expires: now.Add(time.Hour), WindowFailures: 5, WindowEnd: &now,
	}}
	decline, err := svc.verifyCode(t.Context(), tx, key, "123456")

	decision, ok := errors.AsType[*users.Error](decline)
	if err != nil || !ok || decision.Code != "code_invalid" || !tx.recorded || tx.consumed {
		t.Fatalf("expected committed failure, got %v, %v", decline, err)
	}

	code := tx.code
	if code.Failures != 1 || code.WindowFailures != 1 || code.WindowStart == nil || code.WindowEnd == nil ||
		!code.WindowStart.Equal(now) || !code.WindowEnd.Equal(now.Add(15*time.Minute)) {
		t.Fatal("wrong failure window", code)
	}

	tx.failure = errors.New("write failed")
	decline, err = svc.verifyCode(t.Context(), tx, key, "123456")
	if !errors.Is(err, tx.failure) || decline != nil {
		t.Fatalf("expected rollback, got %v, %v", decline, err)
	}
}
