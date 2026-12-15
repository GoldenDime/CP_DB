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

// ReportQuery задаёт период отчёта. Начальная дата включается, конечная исключается.
type ReportQuery struct {
	From, To      time.Time
	GroupID       int
	MinMarks      int
	Sort          string
	Desc          bool
	Offset, Limit int
}

type Rows []json.RawMessage

type StudentTransfer struct {
	StudentID int64
	GroupID   int
	Reason    string
}

type RoleChange struct {
	UserID int64
	Role   string
}

type UserAction struct {
	UserID int64
	Reason string
}

type TeacherAction struct {
	TeacherID int64
	Reason    string
}

type TeacherLink struct {
	TeacherID int64
	UserID    int64
	Reason    string
}

type TeacherUser struct {
	Name         string
	Email        string
	PasswordHash string
}
