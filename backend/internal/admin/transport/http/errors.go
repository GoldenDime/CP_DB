package adminhttp

import (
	"errors"
	"net/http"

	"github.com/goldendime/it_project/backend/internal/admin/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

// Ответ содержит только публичный код. Обёртка может содержать ошибку SQL и данные пользователя.
var errorStatuses = map[error]int{
	admin.ErrForbidden:           http.StatusForbidden,
	admin.ErrPasswordDisabled:    http.StatusForbidden,
	admin.ErrMissing:             http.StatusNotFound,
	admin.ErrUserDisabled:        http.StatusConflict,
	admin.ErrUserActive:          http.StatusConflict,
	admin.ErrTeacherLinked:       http.StatusConflict,
	admin.ErrTeacherNotLinked:    http.StatusConflict,
	admin.ErrTeacherRoleRequired: http.StatusConflict,
	admin.ErrOnboardingCompleted: http.StatusConflict,
	admin.ErrGroupConflict:       http.StatusConflict,
	admin.ErrSlotExists:          http.StatusConflict,
	admin.ErrSlotInUse:           http.StatusConflict,
	admin.ErrEmailTaken:          http.StatusConflict,
	admin.ErrConflict:            http.StatusConflict,
	admin.ErrValidation:          http.StatusUnprocessableEntity,
	admin.ErrBusy:                http.StatusServiceUnavailable,
	admin.ErrTimeout:             http.StatusServiceUnavailable,
	admin.ErrUnavailable:         http.StatusServiceUnavailable,
}

func writeError(w http.ResponseWriter, err error) {
	if field, ok := errors.AsType[admin.InvalidField](err); ok {
		web.FieldError(w, string(field))
		return
	}

	for cause, status := range errorStatuses {
		if errors.Is(err, cause) {
			web.Fail(w, status, cause.Error())
			return
		}
	}

	web.InternalError(w)
}
