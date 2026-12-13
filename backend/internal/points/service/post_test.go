package service

import (
	"context"
	"errors"
	p "github.com/goldendime/it_project/backend/internal/points/pkg"
	"testing"
)

type fixtureStore struct {
	existing  *p.Operation
	allowed   bool
	inserted  int
	validated string
	err       error
}

func (f *fixtureStore) Find(context.Context, int64, string) (*p.Operation, error) {
	return f.existing, f.err
}
func (f *fixtureStore) CanAwardAttendance(context.Context, p.Operation) (bool, error) {
	f.validated = "attendance"
	return f.allowed, nil
}
func (f *fixtureStore) MatchesPurchase(context.Context, p.Operation) (bool, error) {
	f.validated = "order"
	return f.allowed, nil
}
func (f *fixtureStore) MatchesUncompensatedOriginal(_ context.Context, _ p.Operation, kind string) (bool, error) {
	f.validated = kind
	return f.allowed, nil
}
func (f *fixtureStore) Insert(context.Context, p.Operation) (int64, error) {
	f.inserted++
	return 13, nil
}
func TestBP1_BP19_BP22_PostingRequiresMatchingSource(t *testing.T) {
	base := p.Operation{StudentID: 1, ActorID: 2, Key: "k", Amount: 10, Type: "attendance_award", AttendanceID: 5}
	for _, tc := range []struct {
		name, kind, validates       string
		amount                      int64
		attendance, order, original int64
		bad                         bool
	}{
		{"award", "attendance_award", "attendance", 10, 5, 0, 0, false},
		{"negative award", "attendance_award", "", -1, 5, 0, 0, true},
		{"purchase", "order_purchase", "order", -10, 0, 6, 0, false},
		{"positive purchase", "order_purchase", "", 10, 0, 6, 0, true},
		{"reversal", "attendance_reversal", "attendance_award", -10, 5, 0, 42, false},
		{"cancel", "order_cancel", "order_purchase", 10, 0, 6, 43, false},
		{"refund", "order_refund", "order_purchase", 10, 0, 6, 43, false},
		{"transfer", "transfer", "", 10, 0, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op := base
			op.Type, op.Amount, op.AttendanceID, op.OrderID, op.OriginalID = tc.kind, tc.amount, tc.attendance, tc.order, tc.original
			r := fixtureStore{allowed: true}
			id, err := Post(t.Context(), &r, op)
			if tc.bad {
				if !errors.Is(err, p.ErrInvalid) || r.inserted != 0 {
					t.Fatal(id, err)
				}
				return
			}
			if err != nil || id != 13 || r.validated != tc.validates {
				t.Fatal(id, err, r)
			}
			r.allowed = false
			if _, err = Post(t.Context(), &r, op); !errors.Is(err, p.ErrInvalid) {
				t.Fatal(err)
			}
		})
	}
	self := base
	self.ActorID = self.StudentID
	if _, err := Post(t.Context(), &fixtureStore{}, self); !errors.Is(err, p.ErrSelf) {
		t.Fatal(err)
	}
}
func TestBP23_ReplayAndConflictingParameters(t *testing.T) {
	existing := p.Operation{ID: 42, StudentID: 5, ActorID: 5, Key: "attempt", Type: "order_purchase", OrderID: 2, Amount: -10}
	r := &fixtureStore{existing: &existing}
	op := existing
	op.ID = 0
	if id, err := Post(t.Context(), r, op); err != nil || id != 42 || r.inserted != 0 {
		t.Fatal(id, err)
	}
	op.Amount = -9
	if _, err := Post(t.Context(), r, op); !errors.Is(err, p.ErrConflict) {
		t.Fatal(err)
	}
	op.Key = ""
	if _, err := Post(t.Context(), r, op); !errors.Is(err, p.ErrInvalid) {
		t.Fatal(err)
	}
	r.err = errors.New("read error")
	if _, err := Post(t.Context(), r, existing); !errors.Is(err, r.err) {
		t.Fatal(err)
	}
}
