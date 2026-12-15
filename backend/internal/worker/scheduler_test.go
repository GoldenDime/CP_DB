package worker

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRefreshAfterReconcile(t *testing.T) {
	t.Parallel()

	failure := errors.New("reconciliation failed")
	for _, test := range []struct {
		name string
		err  error
	}{{"success", nil}, {"failure", failure}} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var reconciled, refreshed bool
			tasks := Tasks{
				Reconcile: func(context.Context) (int, error) { reconciled = true; return 0, test.err },
				RefreshReports: func(context.Context) error {
					if !reconciled {
						t.Fatal("refresh before reconciliation")
					}

					refreshed = true
					return nil
				},
			}
			err := tasks.reconcileAndRefresh(t.Context())
			if !errors.Is(err, test.err) || refreshed != (test.err == nil) {
				t.Fatalf("refresh=%t, error=%v", refreshed, err)
			}
		})
	}
}

func TestNextImport(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, time.December, 31, 3, 0, 0, 0, time.UTC)
	if d := untilImport(at.Add(-time.Minute), at); d != time.Minute {
		t.Fatal(d)
	}
	if d := untilImport(at.Add(time.Minute), at); d != 23*time.Hour+59*time.Minute {
		t.Fatal(d)
	}
}
