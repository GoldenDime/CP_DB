package postgres

import (
	"context"
	"strings"
)

// Domains возвращает домены в заданном администратором порядке. Первый принадлежит студентам.
func (t transaction) Domains(ctx context.Context) ([]string, error) {
	var s string
	const query = `
		SELECT value
		FROM parameters
		WHERE code = 'email_domains'
	`
	err := t.QueryRow(ctx, query).Scan(&s)

	return strings.Split(s, ","), err
}

// CodeMinutes читает текущий срок действия нового кода и нового окна ошибок.
func (t transaction) CodeMinutes(ctx context.Context) (int, error) {
	var i int
	const query = `
		SELECT value::int
		FROM parameters
		WHERE code = 'code_window_minutes'
	`
	err := t.QueryRow(ctx, query).Scan(&i)

	return i, err
}
