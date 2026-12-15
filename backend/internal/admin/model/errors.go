package admin

import "errors"

// Два отказа для отключённой учётной записи различаются по смыслу.
// Назначение роли конфликтует с состоянием пользователя, а вход по паролю запрещён.
var (
	ErrForbidden           = errors.New("forbidden")
	ErrMissing             = errors.New("not_found")
	ErrUserDisabled        = errors.New("account_disabled")
	ErrPasswordDisabled    = errors.New("account_disabled")
	ErrUserActive          = errors.New("account_active")
	ErrTeacherLinked       = errors.New("teacher_already_linked")
	ErrTeacherNotLinked    = errors.New("teacher_not_linked")
	ErrTeacherRoleRequired = errors.New("teacher_role_required")
	ErrOnboardingCompleted = errors.New("onboarding_completed")
	ErrGroupConflict       = errors.New("group_mapping_conflict")
	ErrSlotExists          = errors.New("slot_exists")
	ErrSlotInUse           = errors.New("slot_in_use")
	ErrEmailTaken          = errors.New("email_taken")
	ErrConflict            = errors.New("conflict")
	ErrValidation          = errors.New("validation_failed")
	ErrBusy                = errors.New("busy_retry")
	ErrTimeout             = errors.New("db_timeout")
	ErrUnavailable         = errors.New("db_unavailable")
)

// InvalidField указывает на параметр, который можно исправить в запросе.
type InvalidField string

func (e InvalidField) Error() string { return "invalid field: " + string(e) }

func (e InvalidField) Unwrap() error { return ErrValidation }
