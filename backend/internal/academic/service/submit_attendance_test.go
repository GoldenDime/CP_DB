package service

import (
	"errors"
	"slices"
	"strings"
	"testing"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

func TestBP7_BP8_ValidateMarks(t *testing.T) {
	zero, negative := int64(0), int64(-1)
	first := a.Mark{StudentID: 1, GroupID: 2, Status: a.Present, Key: "aaaaaaaa-1111-2222-3333-444444444444"}
	second := a.Mark{StudentID: 2, GroupID: 2, Status: a.Absent, Key: "BBBBBBBB-1111-2222-3333-444444444444"}
	sameStudent := second
	sameStudent.StudentID = first.StudentID
	sameKey := second
	sameKey.Key = strings.ToUpper(first.Key)

	wrongStatus := first
	wrongStatus.Status = "unknown"
	for _, tc := range []struct {
		name    string
		version *int64
		marks   []a.Mark
		want    []string
		err     error
	}{
		{"нет версии", nil, []a.Mark{}, nil, a.ErrValidation},
		{"отрицательная версия", &negative, []a.Mark{}, nil, a.ErrValidation},
		{"список null", &zero, nil, nil, a.ErrValidation},
		{"пустой список", &zero, []a.Mark{}, []string{}, nil},
		{"повтор студента", &zero, []a.Mark{first, sameStudent}, nil, a.ErrValidation},
		{"тот же ключ в другом регистре", &zero, []a.Mark{first, sameKey}, nil, a.ErrValidation},
		{"неизвестный статус", &zero, []a.Mark{wrongStatus}, nil, a.ErrValidation},
		{"порядок блокировки", &zero, []a.Mark{second, first}, []string{first.Key, strings.ToLower(second.Key)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys, err := validateMarks(a.Batch{Version: tc.version, Marks: tc.marks})
			if !errors.Is(err, tc.err) || !slices.Equal(keys, tc.want) {
				t.Fatalf("keys=%v err=%v, want %v %v", keys, err, tc.want, tc.err)
			}
		})
	}
}

func TestBP9_BP20_CheckReplay(t *testing.T) {
	old := a.SavedMark{ID: 1, GroupID: 2, Status: a.Present}
	mark := a.Mark{StudentID: 3, GroupID: 2, Status: a.Present}
	award := points.Operation{AttendanceID: 1, StudentID: 3, Type: points.AttendanceAward, Amount: 10}
	other := award
	other.AttendanceID = 4
	for _, tc := range []struct {
		name   string
		change markChange
		op     points.Operation
		err    error
	}{
		{"точное исправление", markChange{rate: 10, correction: true}, award, nil},
		{"другая сумма исправления", markChange{rate: 20, correction: true}, award, points.ErrConflict},
		{"ставка преподавателя изменилась", markChange{rate: 20}, award, nil},
		{"ключ другой отметки", markChange{rate: 10}, other, points.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.change.checkReplay(old, mark, tc.op); !errors.Is(err, tc.err) {
				t.Fatalf("got %v want %v", err, tc.err)
			}
		})
	}
}
