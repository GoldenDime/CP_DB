package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

func TestBP21Reason(t *testing.T) {
	for _, raw := range []string{"", " ", "name@example.test", "abc\ndef", "abc\x00def", strings.Repeat("я", 301)} {
		if _, err := reasonValue(raw); !errors.Is(err, admin.InvalidField("reason")) {
			t.Fatalf("invalid reason accepted: %q, err=%v", raw, err)
		}
	}

	reason := strings.Repeat("я", 300)
	if actual, err := reasonValue("  " + reason + "  "); err != nil || actual != reason {
		t.Fatalf("valid reason: %q err=%v", actual, err)
	}
}

func TestFT4ParameterBounds(t *testing.T) {
	for _, tt := range []struct {
		code, value string
		valid       bool
	}{
		{"return_days", "0", true}, {"return_days", "999", true}, {"return_days", "1000", false},
		{"code_window_minutes", "0", false}, {"code_window_minutes", "60", true},
		{"points_per_lesson", "9999", true}, {"points_per_lesson", "01", false},
		{"email_domains", "university.test,staff.test", true}, {"email_domains", "x.test,x.test", false},
		{"other", "1", false},
	} {
		err := validateParameter(tt.code, tt.value)
		if (err == nil) != tt.valid {
			t.Errorf("%s=%s: %v", tt.code, tt.value, err)
		}
	}
}

type stubRepo struct {
	tx        Tx
	commitErr error
}

func (r stubRepo) Within(ctx context.Context, _ int64, _ string, run func(context.Context, Tx) error) error {
	if err := run(ctx, r.tx); err != nil {
		return err
	}
	return r.commitErr
}

type stubPasswords struct{}

func (stubPasswords) Temporary(context.Context) (string, string, error) {
	return "test-password", "hash", nil
}

type teacherTx struct {
	Tx
	admin.Teacher
	admin.Target
}

func (tx teacherTx) ActorIsAdmin(context.Context, int64) (bool, error) { return true, nil }

func (tx teacherTx) LockTeacherByGUID(context.Context, string) (admin.Teacher, error) {
	return tx.Teacher, nil
}

func (tx teacherTx) LockUser(context.Context, int64) (admin.Target, error) { return tx.Target, nil }

func (tx teacherTx) AddTeacherUser(context.Context, admin.TeacherUser) (int64, error) {
	return tx.Target.ID, nil
}

func (teacherTx) GrantRole(context.Context, admin.RoleChange) error { return nil }

func (teacherTx) AttachTeacher(context.Context, admin.TeacherLink) error { return nil }

func TestBP18TeacherPasswordOnlyAfterCommit(t *testing.T) {
	input := admin.NewTeacher{GUID: "abc", Email: "teacher@example.test", Name: "Преподаватель Испытаний"}
	tx := teacherTx{
		Teacher: admin.Teacher{ID: 5},
		Target:  admin.Target{ID: 9, Email: input.Email, Active: true, Teacher: true},
	}
	commitErr := errors.New("commit failed")
	s := New(stubRepo{tx: tx, commitErr: commitErr}, stubPasswords{})

	result, err := s.CreateTeacher(t.Context(), 42, input)
	if !errors.Is(err, commitErr) || result != (admin.Provisioned{}) {
		t.Fatalf("failed commit returned credentials: %+v %v", result, err)
	}

	tx.UserID = tx.Target.ID
	s = New(stubRepo{tx: tx}, stubPasswords{})
	result, err = s.CreateTeacher(t.Context(), 42, input)
	want := admin.Provisioned{TeacherID: 5, UserID: 9}
	if err != nil || result != want {
		t.Fatalf("repeat returned %+v %v", result, err)
	}
}
