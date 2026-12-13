package admin

import (
	"encoding/json"
	"time"
)

type Target struct {
	ID                       int64
	Active, Pending, Teacher bool
	Email                    string
}
type Teacher struct {
	ID     int64
	UserID int64
}
type GroupChange struct {
	ID        int    `json:"group_id,string"`
	OldNumber string `json:"old_number"`
	NewNumber string `json:"new_number"`
	OldCourse int    `json:"old_course"`
	NewCourse int    `json:"new_course"`
}
type GroupState struct {
	Number string
	Course int
}
type Slot struct {
	Number int    `json:"slot_no"`
	Start  string `json:"starts_at"`
	End    string `json:"ends_at"`
}
type NewTeacher struct {
	GUID  string `json:"teacher_guid"`
	Email string `json:"email"`
	Name  string `json:"full_name"`
}
type Provisioned struct {
	UserID    int64  `json:"user_id,string"`
	TeacherID int64  `json:"teacher_id,string"`
	Password  string `json:"temporary_password,omitempty"`
}
type Filter struct {
	Search, Table, Record, Action string
	Offset, Limit                 int
}

// ReportQuery holds the parameters of an analytical report.
// The period is [From, To): From is included, To is not.
type ReportQuery struct {
	From, To      time.Time
	GroupID       int
	MinMarks      int
	Sort          string
	Desc          bool
	Offset, Limit int
}
type Rows []json.RawMessage
