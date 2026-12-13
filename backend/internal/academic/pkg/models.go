package academic

import (
	"errors"
	"time"
)

var ErrBusy = errors.New("job already running")
var ErrDatabase = errors.New("import database failure")
var ErrSource = errors.New("schedule source failure")
var ErrMissing = errors.New("not found")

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
type Balance struct {
	Balance   int64      `json:"balance,string"`
	Available int64      `json:"available,string"`
	Debt      int64      `json:"debt,string"`
	Updated   time.Time  `json:"updated_at"`
	Checked   *time.Time `json:"checked_at"`
}
type Movement struct {
	ID           int64     `json:"operation_id,string"`
	Type         string    `json:"type"`
	Amount       int64     `json:"amount,string"`
	Created      time.Time `json:"created_at"`
	Attendance   *int64    `json:"attendance_id,string"`
	Order        *int64    `json:"order_id,string"`
	Original     *int64    `json:"original_operation_id,string"`
	Compensation *int64    `json:"compensation_operation_id,string"`
	Description  string    `json:"description"`
	Reason       *string   `json:"compensation_reason"`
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
type Problem struct {
	Status int
	Code   string
}

func (p Problem) Error() string { return p.Code }

type Movements struct {
	Items []Movement `json:"items"`
	Total int64      `json:"total"`
	Page  int        `json:"page"`
	Size  int        `json:"page_size"`
}
type Attendance struct {
	Items   []StudentMark `json:"items"`
	Total   int           `json:"total"`
	Present int           `json:"present"`
	Percent *float64      `json:"percent"`
	From    string        `json:"from"`
	To      string        `json:"to"`
}
