package service

import (
	"context"
	"time"

	d "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
)

type Tx interface {
	List(context.Context, string, d.Filter) (d.Rows, error)
	ActorIsAdmin(context.Context, int64) (bool, error)
	LockUser(context.Context, int64) (d.Target, error)
	LockTeacher(context.Context, int64) (d.Teacher, error)
	LockGUID(context.Context, string) (d.Teacher, error)
	AddTeacherUser(context.Context, string, string, string) (int64, error)
	Attach(context.Context, int64, int64) error
	SetRole(context.Context, int64, string, bool) error
	Detach(context.Context, int64) error
	ReplacePassword(context.Context, int64, string) error
	Revoke(context.Context, int64) error
	Disable(context.Context, int64) error
	Anonymize(context.Context, int64, string, string) error
	SetParameter(context.Context, string, string, int64) error
	LockRoster(context.Context) error
	MoveStudent(context.Context, int64, int) error
	LockGroup(context.Context, int) (d.GroupState, error)
	RenameGroup(context.Context, int, string, int) error
	LockSlot(context.Context, int) (bool, error)
	SlotUsed(context.Context, int) (bool, error)
	SaveSlot(context.Context, d.Slot, bool) error
	Report(context.Context, string, d.ReportQuery) (d.Rows, error)
	RefreshAttendance(context.Context) (time.Time, error)
}
type Repo interface {
	Within(context.Context, int64, string, func(Tx) error) error
}
type Passwords interface {
	Temporary(context.Context) (string, string, error)
}
type Service struct {
	db        Repo
	passwords Passwords
}

func New(db Repo, p Passwords) *Service { return &Service{db: db, passwords: p} }
