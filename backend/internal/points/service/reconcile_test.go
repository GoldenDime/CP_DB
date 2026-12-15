package service

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type reconcileStore struct {
	Repository
	checked []int64
	failure error
}

func (s *reconcileStore) NextStudents(_ context.Context, after int64, limit int) ([]int64, error) {
	if limit != 256 {
		return nil, errors.New("unexpected batch size")
	}

	var ids []int64
	for id := after + 1; id <= 258 && len(ids) < limit; id++ {
		ids = append(ids, id)
	}

	return ids, nil
}

func (s *reconcileStore) CheckBalance(_ context.Context, studentID int64) (bool, error) {
	s.checked = append(s.checked, studentID)
	if studentID == 257 && s.failure != nil {
		return false, s.failure
	}

	return studentID%3 == 0, nil
}

func TestBP10_ReconcileBalancesCountsCommittedRepairs(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name       string
		err        error
		wantChecks int
		wantFixed  int
	}{
		{"two batches", nil, 258, 86},
		{"second batch failed", errors.New("check failed"), 257, 85},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := &reconcileStore{failure: tt.err}
			fixed, err := New(store).ReconcileBalances(t.Context())
			if !errors.Is(err, tt.err) || fixed != tt.wantFixed {
				t.Fatalf("fixed %d, err %v", fixed, err)
			}

			want := make([]int64, tt.wantChecks)
			for i := range want {
				want[i] = int64(i + 1)
			}

			if !slices.Equal(store.checked, want) {
				t.Fatalf("checked %v", store.checked)
			}
		})
	}
}
