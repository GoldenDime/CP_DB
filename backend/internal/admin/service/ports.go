package service

import (
	"context"
	"time"

	"github.com/goldendime/it_project/backend/internal/admin/model"
)

// Tx позволяет проверить исполнителя, изменить данные и записать аудит за одну транзакцию.
type Tx interface {
	// ActorIsAdmin проверяет, что учётная запись исполнителя активна и ему назначена роль
	// администратора.
	ActorIsAdmin(context.Context, int64) (bool, error)

	// ReasonContainsName проверяет, встречается ли в причине изменения известное системе ФИО.
	ReasonContainsName(context.Context, string) (bool, error)

	// List возвращает страницу записей выбранного раздела админки с учётом фильтров.
	List(context.Context, string, admin.Filter) (admin.Rows, error)

	// LockUser блокирует учётную запись и возвращает её состояние перед изменением.
	LockUser(context.Context, int64) (admin.Target, error)

	// GrantRole назначает пользователю роль.
	GrantRole(context.Context, admin.RoleChange) error

	// RevokeRole снимает с пользователя указанную роль.
	RevokeRole(context.Context, admin.RoleChange) error

	// Disable запрещает вход в учётную запись, сохраняя историю пользователя.
	Disable(context.Context, int64) error

	// RevokeSessions завершает все сессии выбранного пользователя.
	RevokeSessions(context.Context, int64) error

	// Anonymize заменяет почту и ФИО обезличенными значениями и делает прежний пароль непригодным для
	// входа.
	Anonymize(context.Context, int64, string) error

	// LockTeacher блокирует запись преподавателя по ID и возвращает текущую привязку к аккаунту.
	LockTeacher(context.Context, int64) (admin.Teacher, error)

	// LockTeacherByGUID находит и блокирует преподавателя по внешнему коду из расписания МАИ.
	LockTeacherByGUID(context.Context, string) (admin.Teacher, error)

	// AddTeacherUser создаёт учётную запись преподавателя и возвращает ID пользователя.
	AddTeacherUser(context.Context, admin.TeacherUser) (int64, error)

	// AttachTeacher связывает преподавателя из расписания с учётной записью.
	AttachTeacher(context.Context, admin.TeacherLink) error

	// DetachTeacher снимает привязку преподавателя к учётной записи, сохраняя его занятия.
	DetachTeacher(context.Context, int64) error

	// ReplacePassword записывает новый хеш пароля в учётную запись.
	ReplacePassword(context.Context, int64, string) error

	// LockRoster исключает одновременный перевод студента и сдачу ведомости с прежним составом группы.
	LockRoster(context.Context) error

	// MoveStudent меняет текущую группу студента, сохраняя группу в старых отметках.
	MoveStudent(context.Context, admin.StudentTransfer) error

	// LockGroup блокирует группу и возвращает её текущие номер и курс.
	LockGroup(context.Context, int) (admin.GroupState, error)

	// RenameGroup меняет номер и курс группы без смены её ID.
	RenameGroup(context.Context, int, admin.GroupState) error

	// SetParameter сохраняет значение параметра, автора и время изменения.
	SetParameter(context.Context, string, string, int64) error

	// LockSlot блокирует время пары по её номеру. Возвращает false, если такой пары в сетке нет.
	LockSlot(context.Context, int) (bool, error)

	// SlotUsed проверяет, есть ли занятия с этим номером пары.
	SlotUsed(context.Context, int) (bool, error)

	// CreateSlot добавляет в сетку номер пары и время её начала и окончания.
	CreateSlot(context.Context, admin.Slot) error

	// UpdateSlot меняет время начала и окончания пары, сохраняя её номер.
	UpdateSlot(context.Context, admin.Slot) error

	// Report формирует выбранный отчёт по заданным параметрам.
	Report(context.Context, string, admin.ReportQuery) (admin.Rows, error)

	// RefreshAttendance пересчитывает месячную сводку посещаемости по группам и возвращает время
	// обновления.
	RefreshAttendance(context.Context) (time.Time, error)
}

type Repository interface {
	// Within выполняет действие администратора в транзакции и передаёт в аудит ID исполнителя и причину.
	Within(context.Context, int64, string, func(context.Context, Tx) error) error
}

// Passwords генерирует одноразовый пароль и его хеш по тем же правилам, что и при входе.
type Passwords interface {
	// Temporary генерирует временный пароль для выдачи пользователю и его хеш для хранения в базе.
	Temporary(context.Context) (password, hash string, err error)
}

type Service struct {
	db        Repository
	passwords Passwords
}

func New(db Repository, passwords Passwords) *Service {
	return &Service{db: db, passwords: passwords}
}
