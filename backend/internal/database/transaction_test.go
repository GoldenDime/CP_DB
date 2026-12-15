package database

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRetry(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, code         string
		enabled            bool
		failures, attempts int
	}{
		{"deadlock", "40P01", true, 1, 2},
		{"serialization", "40001", true, 2, 3},
		{"limit", "40001", true, 10, 4},
		{"duplicate", "23505", true, 1, 1},
		{"disabled", "40P01", false, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			failure := fmt.Errorf("query: %w", &pgconn.PgError{Code: tc.code})
			attempts := 0
			err := run(t.Context(), tc.enabled, func() error {
				attempts++
				if attempts <= tc.failures {
					return failure
				}

				return nil
			})
			var want error
			if tc.attempts <= tc.failures {
				want = failure
			}

			if attempts != tc.attempts || !errors.Is(err, want) {
				t.Fatalf("attempts=%d, error=%v", attempts, err)
			}
		})
	}
}
