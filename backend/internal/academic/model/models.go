// Package academic описывает занятия, ведомости и посещаемость.
package academic

import (
	"errors"
	"time"
)

var (
	ErrBusy     = errors.New("job already running")
	ErrDatabase = errors.New("import database failure")
	ErrSource   = errors.New("schedule source failure")
	ErrMissing  = errors.New("not found")

	ErrValidation = errors.New("validation_error")
	ErrForbidden  = errors.New("forbidden")
	ErrUnlinked   = errors.New("schedule_not_linked")
	ErrRevision   = errors.New("attendance_revision_conflict")
	ErrRoster     = errors.New("attendance_roster_conflict")
	ErrNotOpen    = errors.New("attendance_not_open")
	ErrLocked     = errors.New("attendance_locked")
	ErrGroup      = errors.New("student_not_in_lesson")
	ErrAmount     = errors.New("amount_required")
	ErrRetry      = errors.New("busy_retry")
	ErrTimeout    = errors.New("db_timeout")
)

const (
	Present = "present"
	Absent  = "absent"
)

// SavedMark сохраняет группу на дату занятия даже после перевода студента.
type SavedMark struct {
	ID      int64
	Status  string
	GroupID int
}

type Mark struct {
	StudentID int64  `json:"student_id,string"`
	GroupID   int    `json:"group_id"`
	Status    string `json:"status"`
	Key       string `json:"idempotency_key"`
}

type Batch struct {
	Version *int64 `json:"expected_version,string"`
	Marks   []Mark `json:"marks"`
}

type Correction struct {
	Mark
	Version *int64 `json:"expected_version,string"`
	Amount  *int64 `json:"amount,string"`
	Reason  string `json:"reason"`
}

type SheetState struct {
	Version    int64
	Submitted  *time.Time
	Teacher    *int64
	Start, End time.Time
}

type Lesson struct {
	ID        int64      `json:"id,string"`
	Date      string     `json:"lesson_date"`
	Slot      int        `json:"slot_no"`
	StartsAt  string     `json:"starts_at"`
	EndsAt    string     `json:"ends_at"`
	Subject   string     `json:"subject_name"`
	Kind      string     `json:"kind"`
	Room      *string    `json:"room"`
	Groups    []string   `json:"group_numbers"`
	Submitted *time.Time `json:"attendance_submitted_at"`
	Version   int64      `json:"attendance_version,string"`
	CanEdit   bool       `json:"can_edit"`
}

type RosterRow struct {
	StudentID int64   `json:"student_id,string"`
	GroupID   int     `json:"group_id"`
	Group     string  `json:"group_number"`
	FullName  string  `json:"full_name"`
	Status    *string `json:"status"`
	IsNew     bool    `json:"is_new"`
	ReadOnly  bool    `json:"read_only"`
}

type StudentMark struct {
	ID      int64  `json:"attendance_id,string"`
	Date    string `json:"lesson_date"`
	Slot    int    `json:"slot_no"`
	Subject string `json:"subject_name"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Points  int64  `json:"points,string"`
}

type Sheet struct {
	LessonID  int64       `json:"lesson_id,string"`
	Version   int64       `json:"attendance_version,string"`
	Submitted *time.Time  `json:"attendance_submitted_at"`
	CanEdit   bool        `json:"can_edit"`
	Marks     []RosterRow `json:"marks"`
}

type Attendance struct {
	Items   []StudentMark `json:"items"`
	Total   int           `json:"total"`
	Present int           `json:"present"`
	Percent *float64      `json:"percent"`
	From    string        `json:"from"`
	To      string        `json:"to"`
}
