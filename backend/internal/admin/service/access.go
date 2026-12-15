package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

// В журнале сохраняется текст причины. Не принимаем адреса почты и многострочные значения.
func reasonValue(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > 300 || strings.ContainsAny(reason, "@\r\n\x00") {
		return "", admin.InvalidField("reason")
	}

	return reason, nil
}

// Роль может измениться после входа. Для чтения закрытых данных и записи
// перепроверяем её в той же транзакции, где выполняется действие.
func (s *Service) withAdmin(ctx context.Context, actor int64, reason string, fn func(context.Context, Tx) error) error {
	return s.db.Within(ctx, actor, reason, func(ctx context.Context, tx Tx) error {
		ok, err := tx.ActorIsAdmin(ctx, actor)
		if err != nil {
			return fmt.Errorf("check administrator: %w", err)
		}
		if !ok {
			return admin.ErrForbidden
		}
		if reason != "" {
			containsName, err := tx.ReasonContainsName(ctx, reason)
			if err != nil {
				return fmt.Errorf("check audit reason: %w", err)
			}
			if containsName {
				return admin.InvalidField("reason")
			}
		}

		return fn(ctx, tx)
	})
}

var auditActions = map[string]bool{"INSERT": true, "UPDATE": true, "DELETE": true}

// List возвращает страницу справочника или журнала с применёнными фильтрами.
func (s *Service) List(ctx context.Context, actor int64, kind string, filter admin.Filter) (admin.Rows, error) {
	if filter.Limit < 1 || filter.Limit > 100 || filter.Offset < 0 ||
		len(filter.Search) > 255 || len(filter.Table) > 63 || len(filter.Record) > 100 ||
		(filter.Action != "" && !auditActions[filter.Action]) {
		return nil, admin.InvalidField("filter")
	}

	var rows admin.Rows
	err := s.withAdmin(ctx, actor, "", func(ctx context.Context, tx Tx) error {
		var err error
		rows, err = tx.List(ctx, kind, filter)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", kind, err)
	}

	return rows, nil
}
