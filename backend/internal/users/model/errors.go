package users

import (
	"errors"
	"time"
)

// ErrMissing позволяет отличить отсутствие записи от недоступности БД.
var ErrMissing = errors.New("record missing")

// Error описывает отказ сценария. HTTP-статус и формат ответа выбирает транспорт.
type Error struct {
	Code           string
	Field          string
	RetryIn        time.Duration
	CurrentVersion string
}

// Error возвращает стабильный код без почты, пароля и технических деталей.
func (e *Error) Error() string { return e.Code }

// Invalid отмечает поле, которое пользователь может исправить.
func Invalid(field string) error {
	return &Error{Code: "validation_failed", Field: field}
}

// Retry передаёт оставшееся время блокировки без округления.
func Retry(code string, delay time.Duration) error {
	return &Error{Code: code, RetryIn: delay}
}
