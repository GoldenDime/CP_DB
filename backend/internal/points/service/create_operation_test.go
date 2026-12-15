package service

import (
	"context"
	"errors"
	"testing"

	"github.com/goldendime/it_project/backend/internal/points/model"
)

type operationStore struct {
	OperationRepository
	existing *points.Operation
	mark     *points.AttendanceSource
	purchase *points.PurchaseSource
	original *points.OriginalOperation
	checked  string
	inserted []points.CreateOperationParams
	findErr  error
	checkErr error
	writeErr error
}

func (s *operationStore) GetOperation(context.Context, int64, string) (*points.Operation, error) {
	return s.existing, s.findErr
}

func (s *operationStore) GetAttendanceSource(context.Context, int64) (*points.AttendanceSource, error) {
	s.checked = "attendance"
	return s.mark, s.checkErr
}

func (s *operationStore) GetPurchaseSource(context.Context, int64) (*points.PurchaseSource, error) {
	s.checked = "order"
	return s.purchase, s.checkErr
}

func (s *operationStore) GetOriginalOperation(context.Context, int64) (*points.OriginalOperation, error) {
	s.checked = "original"
	return s.original, s.checkErr
}

func (s *operationStore) InsertOperation(_ context.Context, p points.CreateOperationParams) (int64, error) {
	s.inserted = append(s.inserted, p)
	return 13, s.writeErr
}

func TestBP1_BP19_BP22_CreateOperationRequiresMatchingSource(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		kind       points.OperationType
		amount     int64
		attendance int64
		order      int64
		original   int64
		check      string
	}{
		{"award", points.AttendanceAward, 10, 5, 0, 0, "attendance"},
		{"purchase", points.OrderPurchase, -10, 0, 6, 0, "order"},
		{"reversal", points.AttendanceReversal, -10, 5, 0, 42, "original"},
		{"cancel", points.OrderCancel, 10, 0, 6, 43, "original"},
		{"refund", points.OrderRefund, 10, 0, 6, 43, "original"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := points.CreateOperationParams{
				StudentID: 1, ActorID: 2, Key: "k", Type: tt.kind, Amount: tt.amount,
				AttendanceID: tt.attendance, OrderID: tt.order, OriginalID: tt.original,
			}
			store := &operationStore{
				mark:     &points.AttendanceSource{StudentID: 1, TeacherID: 2, Status: "present"},
				purchase: &points.PurchaseSource{StudentID: 1, Price: 10},
				original: &points.OriginalOperation{Type: points.OrderPurchase, StudentID: 1, Amount: -10, OrderID: 6},
			}
			if tt.kind == points.AttendanceReversal {
				store.original = &points.OriginalOperation{Type: points.AttendanceAward, StudentID: 1, Amount: 10, AttendanceID: 5}
			}

			writer := NewWriter(store)
			id, err := writer.CreateOperation(t.Context(), p)
			if err != nil || id != 13 || store.checked != tt.check || len(store.inserted) != 1 || store.inserted[0] != p {
				t.Fatalf("CreateOperation = %d, %v, check = %q, inserted = %+v", id, err, store.checked, store.inserted)
			}

			store.mark, store.purchase, store.original = nil, nil, nil
			id, err = writer.CreateOperation(t.Context(), p)
			if !errors.Is(err, points.ErrInvalid) || id != 0 || len(store.inserted) != 1 {
				t.Fatalf("rejected source = %d, %v, inserted = %+v", id, err, store.inserted)
			}
		})
	}
}

func TestBP1_BP19_BP22_CreateOperationRejectsInvalidParams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change func(*points.CreateOperationParams)
		want   error
	}{
		{"self award", func(p *points.CreateOperationParams) { p.ActorID = p.StudentID }, points.ErrSelf},
		{"missing actor", func(p *points.CreateOperationParams) { p.ActorID = 0 }, points.ErrInvalid},
		{"missing student", func(p *points.CreateOperationParams) { p.StudentID = 0 }, points.ErrInvalid},
		{"empty key", func(p *points.CreateOperationParams) { p.Key = "" }, points.ErrInvalid},
		{"transfer", func(p *points.CreateOperationParams) { p.Type = "transfer" }, points.ErrInvalid},
		{"negative award", func(p *points.CreateOperationParams) { p.Amount = -1 }, points.ErrInvalid},
		{"zero award", func(p *points.CreateOperationParams) { p.Amount = 0 }, points.ErrInvalid},
		{"missing source", func(p *points.CreateOperationParams) { p.AttendanceID = 0 }, points.ErrInvalid},
		{"two sources", func(p *points.CreateOperationParams) { p.OrderID = 1 }, points.ErrInvalid},
		{"award with original", func(p *points.CreateOperationParams) { p.OriginalID = 42 }, points.ErrInvalid},
		{"positive purchase", func(p *points.CreateOperationParams) {
			p.Type, p.AttendanceID, p.OrderID = points.OrderPurchase, 0, 3
		}, points.ErrInvalid},
		{"negative refund", func(p *points.CreateOperationParams) {
			p.Type, p.AttendanceID, p.OrderID, p.OriginalID, p.Amount = points.OrderRefund, 0, 3, 5, -10
		}, points.ErrInvalid},
		{"positive reversal", func(p *points.CreateOperationParams) {
			p.Type, p.OriginalID = points.AttendanceReversal, 5
		}, points.ErrInvalid},
		{"missing original", func(p *points.CreateOperationParams) {
			p.Type, p.Amount = points.AttendanceReversal, -10
		}, points.ErrInvalid},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := points.CreateOperationParams{
				StudentID: 1, ActorID: 2, Key: "k", Type: points.AttendanceAward, Amount: 10, AttendanceID: 5,
			}
			tt.change(&p)
			store := &operationStore{}
			id, err := NewWriter(store).CreateOperation(t.Context(), p)
			if !errors.Is(err, tt.want) || id != 0 || len(store.inserted) != 0 || store.checked != "" {
				t.Fatalf("CreateOperation = %d, %v, check = %q, inserted = %+v", id, err, store.checked, store.inserted)
			}
		})
	}
}

func TestBP23_ReplayAndConflictingParameters(t *testing.T) {
	t.Parallel()

	store := &operationStore{existing: &points.Operation{
		ID: 42, StudentID: 5, ActorID: 5, Key: "attempt", Type: points.OrderPurchase, OrderID: 2, Amount: -10,
	}}
	p := points.CreateOperationParams{
		StudentID: 5, ActorID: 5, Key: "attempt", Type: points.OrderPurchase, OrderID: 2, Amount: -10,
	}
	writer := NewWriter(store)

	id, err := writer.CreateOperation(t.Context(), p)
	if err != nil || id != 42 || len(store.inserted) != 0 || store.checked != "" {
		t.Fatalf("replay = %d, %v, store = %+v", id, err, store)
	}

	p.Amount = -9
	id, err = writer.CreateOperation(t.Context(), p)
	if !errors.Is(err, points.ErrConflict) || id != 0 || len(store.inserted) != 0 || store.checked != "" {
		t.Fatalf("conflict = %d, %v, store = %+v", id, err, store)
	}
}

func TestBP23_CreateOperationKeepsRepositoryErrors(t *testing.T) {
	t.Parallel()

	cause := errors.New("db error")
	p := points.CreateOperationParams{
		StudentID: 5, ActorID: 5, Key: "attempt", Type: points.OrderPurchase, OrderID: 2, Amount: -10,
	}
	for name, store := range map[string]*operationStore{
		"get":    {findErr: cause},
		"check":  {checkErr: cause},
		"insert": {purchase: &points.PurchaseSource{StudentID: 5, Price: 10}, writeErr: cause},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			id, err := NewWriter(store).CreateOperation(t.Context(), p)
			if !errors.Is(err, cause) || id != 0 {
				t.Fatalf("CreateOperation = %d, %v", id, err)
			}
		})
	}
}

func TestBP1_BP22_CreateOperationRejectsWrongSource(t *testing.T) {
	t.Parallel()

	award := points.CreateOperationParams{
		ActorID: 2, StudentID: 1, Key: "k", Type: points.AttendanceAward, Amount: 10, AttendanceID: 5,
	}
	purchase := points.CreateOperationParams{
		ActorID: 1, StudentID: 1, Key: "k", Type: points.OrderPurchase, Amount: -10, OrderID: 6,
	}
	refund := points.CreateOperationParams{
		ActorID: 2, StudentID: 1, Key: "k", Type: points.OrderRefund, Amount: 10, OrderID: 6, OriginalID: 42,
	}

	tests := []struct {
		name   string
		params points.CreateOperationParams
		store  operationStore
	}{
		{"teacher as student", award, operationStore{
			mark: &points.AttendanceSource{StudentID: 1, TeacherID: 1, Status: "present"},
		}},
		{"absent", award, operationStore{
			mark: &points.AttendanceSource{StudentID: 1, Status: "absent"},
		}},
		{"another student attended", award, operationStore{
			mark: &points.AttendanceSource{StudentID: 3, Status: "present"},
		}},
		{"already awarded", award, operationStore{
			mark: &points.AttendanceSource{StudentID: 1, Status: "present", HasActiveAward: true},
		}},
		{"different price", purchase, operationStore{purchase: &points.PurchaseSource{StudentID: 1, Price: 5}}},
		{"another buyer", purchase, operationStore{purchase: &points.PurchaseSource{StudentID: 3, Price: 10}}},
		{"already refunded", refund, operationStore{
			original: &points.OriginalOperation{Type: points.OrderPurchase, OrderID: 6, StudentID: 1, Amount: -10, Compensated: true},
		}},
		{"wrong original type", refund, operationStore{
			original: &points.OriginalOperation{Type: points.OrderCancel, OrderID: 6, StudentID: 1, Amount: -10},
		}},
		{"another order", refund, operationStore{
			original: &points.OriginalOperation{Type: points.OrderPurchase, OrderID: 7, StudentID: 1, Amount: -10},
		}},
		{"another recipient", refund, operationStore{
			original: &points.OriginalOperation{Type: points.OrderPurchase, OrderID: 6, StudentID: 3, Amount: -10},
		}},
		{"partial refund", refund, operationStore{
			original: &points.OriginalOperation{Type: points.OrderPurchase, OrderID: 6, StudentID: 1, Amount: -20},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			id, err := NewWriter(&tt.store).CreateOperation(t.Context(), tt.params)
			if !errors.Is(err, points.ErrInvalid) || id != 0 || len(tt.store.inserted) != 0 {
				t.Fatalf("CreateOperation = %d, %v, inserted = %+v", id, err, tt.store.inserted)
			}
		})
	}
}
