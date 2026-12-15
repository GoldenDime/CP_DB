package service

import (
	"context"
	"fmt"
	"log/slog"
)

// ReconcileBalances возвращает число исправленных остатков. Каждый студент
// проверяется в своей транзакции, поэтому ошибка не откатывает прошлые исправления.
func (s *Service) ReconcileBalances(ctx context.Context) (int, error) {
	const batchSize = 256
	var after int64
	fixed := 0
	for {
		ids, err := s.repository.NextStudents(ctx, after, batchSize)
		if err != nil {
			return fixed, fmt.Errorf("list balances after %d: %w", after, err)
		}
		if len(ids) == 0 {
			return fixed, nil
		}

		for _, studentID := range ids {
			mismatch, err := s.repository.CheckBalance(ctx, studentID)
			if err != nil {
				return fixed, fmt.Errorf("check student %d balance: %w", studentID, err)
			}
			if mismatch {
				fixed++
				slog.Info("balance_mismatch", "student_id", studentID)
			}
		}

		after = ids[len(ids)-1]
	}
}
