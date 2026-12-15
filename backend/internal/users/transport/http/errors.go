package transport

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/pkg/web"
)

var errorStatus = map[string]int{
	"invalid_credentials":      http.StatusUnauthorized,
	"session_expired":          http.StatusUnauthorized,
	"unauthenticated":          http.StatusUnauthorized,
	"account_disabled":         http.StatusForbidden,
	"not_student_domain":       http.StatusForbidden,
	"conflict":                 http.StatusConflict,
	"email_taken":              http.StatusConflict,
	"consent_version_changed":  http.StatusConflict,
	"onboarding_completed":     http.StatusConflict,
	"student_exists":           http.StatusConflict,
	"code_invalid":             http.StatusUnprocessableEntity,
	"consent_required":         http.StatusUnprocessableEntity,
	"email_domain_not_allowed": http.StatusUnprocessableEntity,
	"validation_failed":        http.StatusUnprocessableEntity,
	"code_attempts_exceeded":   http.StatusTooManyRequests,
	"code_resend_too_soon":     http.StatusTooManyRequests,
	"login_locked":             http.StatusTooManyRequests,
	"rate_limited":             http.StatusTooManyRequests,
	"db_timeout":               http.StatusServiceUnavailable,
	"db_unavailable":           http.StatusServiceUnavailable,
	"busy_retry":               http.StatusServiceUnavailable,
	"mail_unavailable":         http.StatusServiceUnavailable,
}

func writeError(w http.ResponseWriter, err error) {
	if errors.Is(err, users.ErrMissing) {
		web.Fail(w, http.StatusNotFound, "not_found")
		return
	}

	failure, ok := errors.AsType[*users.Error](err)
	if !ok || errorStatus[failure.Code] == 0 {
		web.InternalError(w)
		return
	}

	if failure.Field != "" {
		web.FieldError(w, failure.Field)
		return
	}

	status := errorStatus[failure.Code]
	if status == http.StatusTooManyRequests {
		// Округление вверх не даёт клиенту повторить запрос до окончания блокировки.
		seconds := max(1, int((failure.RetryIn+time.Second-1)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
	}

	var details map[string]any
	if failure.CurrentVersion != "" {
		details = map[string]any{"current_version": failure.CurrentVersion}
	}

	web.Failure(w, status, failure.Code, details)
}
