package web

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
)

// Action разбирает запрос и возвращает данные для JSON-ответа.
type Action func(*http.Request) (any, error)

// Handle отделяет ошибки формата запроса от ошибок конкретного сервиса.
func Handle(status int, action Action, writeError func(http.ResponseWriter, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		result, err := action(r)
		if err != nil {
			if !WriteRequestError(w, err) {
				writeError(w, err)
			}
			return
		}

		if status == http.StatusNoContent {
			w.WriteHeader(status)
			return
		}

		JSON(w, status, result)
	}
}

type requestError struct {
	status int
	code   string
	field  string
}

func (e *requestError) Error() string { return e.code }

// Body разбирает ровно один JSON-объект с известными полями.
func Body[T any](r *http.Request) (T, error) {
	var value T
	if err := Decode(r, &value); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return value, &requestError{status: http.StatusRequestEntityTooLarge, code: "payload_too_large"}
		}
		return value, &requestError{status: http.StatusBadRequest, code: "bad_request"}
	}

	return value, nil
}

// OptionalInt возвращает ноль для отсутствующего параметра.
// Явно переданный ноль недопустим для номеров страниц и идентификаторов.
func OptionalInt(r *http.Request, param string) (int, error) {
	raw := r.URL.Query().Get(param)
	if raw == "" {
		return 0, nil
	}

	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, Invalid(param)
	}

	return n, nil
}

// Invalid связывает ошибку проверки со входным полем формы.
func Invalid(field string) error {
	return &requestError{status: http.StatusUnprocessableEntity, code: "validation_failed", field: field}
}

// WriteRequestError возвращает true, если ответ уже записан.
func WriteRequestError(w http.ResponseWriter, err error) bool {
	e, ok := errors.AsType[*requestError](err)
	if !ok {
		return false
	}
	if e.field != "" {
		FieldError(w, e.field)
		return true
	}

	Fail(w, e.status, e.code)
	return true
}

// FieldError сохраняет формат ошибок форм регистрации и администрирования.
func FieldError(w http.ResponseWriter, field string) {
	JSON(w, http.StatusUnprocessableEntity, map[string]any{"error": map[string]any{
		"code":       "validation_failed",
		"message":    "Проверьте значения полей",
		"details":    nil,
		"fields":     map[string]string{field: "Проверьте значение"},
		"request_id": w.Header().Get("X-Request-ID"),
	}})
}

// InternalError не раскрывает клиенту детали SQL и персональные данные.
func InternalError(w http.ResponseWriter) {
	slog.Error("request failed", "request_id", w.Header().Get("X-Request-ID"))
	Fail(w, http.StatusInternalServerError, "internal")
}
