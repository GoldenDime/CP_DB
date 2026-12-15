// Package service реализует сценарии ведомости, расписания и импорта.
package service

import (
	"context"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/points/model"
)

type Repository interface {
	// ReadSheet читает состояние занятия и состав ведомости в одном снимке базы.
	ReadSheet(ctx context.Context, read func(context.Context, SheetReader) error) error

	// WriteSheet выполняет изменения ведомости и баллов в одной транзакции с указанием автора и причины.
	WriteSheet(ctx context.Context, actorID int64, reason string, write func(context.Context, Tx) error) error

	// Lessons возвращает расписание за день и признак доступности каждой ведомости для правки.
	Lessons(ctx context.Context, actorID int64, date, now time.Time) ([]a.Lesson, error)

	// StudentAttendance выбирает отметки студента за указанный период.
	StudentAttendance(ctx context.Context, studentID int64, from, to time.Time) ([]a.StudentMark, error)
}

// SheetReader читает ревизию и состав ведомости в одном снимке.
type SheetReader interface {
	// LessonState возвращает преподавателя, версию ведомости, время первой сдачи и границы
	// редактирования.
	LessonState(ctx context.Context, lessonID int64) (a.SheetState, error)

	// Roster объединяет текущий состав групп с ранее отмеченными студентами, сохраняя группу из отметки.
	Roster(ctx context.Context, lessonID int64, teacherID *int64) ([]a.RosterRow, error)
}

// Tx проводит все изменения ведомости и баллов в одной транзакции.
type Tx interface {
	SheetReader

	// Points даёт доступ к операциям с баллами в текущей транзакции.
	Points() Points

	// LockRoster берёт разделяемую блокировку состава групп, чтобы студентов не перевели во время сдачи
	// ведомости.
	LockRoster(context.Context) error

	// CorrectionAllowed проверяет принадлежность студента к группе и отсутствие известных ФИО в причине
	// исправления.
	CorrectionAllowed(ctx context.Context, lessonID int64, mark a.Mark, reason string) (bool, error)

	// Rate читает действующую ставку баллов за посещение одной пары.
	Rate(context.Context) (int64, error)

	// Mark ищет сохранённую отметку студента на занятии.
	Mark(ctx context.Context, lessonID, studentID int64) (a.SavedMark, error)

	// SaveMark добавляет отметку или меняет её статус и время, сохраняя исходную группу. Возвращает ID
	// отметки.
	SaveMark(ctx context.Context, lessonID int64, mark a.Mark, attendanceID int64) (int64, error)

	// ActiveAward возвращает ID и сумму начисления, которое ещё не было отменено.
	ActiveAward(ctx context.Context, attendanceID int64) (id, amount int64, err error)

	// FinishSheet повышает версию ведомости и фиксирует время первой сдачи, если оно ещё не задано.
	FinishSheet(ctx context.Context, lessonID int64, now time.Time) (int64, *time.Time, error)
}

type Points interface {
	// LockKey ставит запросы одного исполнителя с одинаковым ключом в очередь до завершения транзакции.
	LockKey(ctx context.Context, actorID int64, key string) error

	// LockBalances блокирует балансы по возрастанию ID студентов, чтобы избежать взаимных блокировок.
	LockBalances(ctx context.Context, studentIDs []int64) error

	// GetOperation ищет операцию по исполнителю и ключу повтора. Возвращает nil, если ключ ещё не
	// использован.
	GetOperation(ctx context.Context, actorID int64, key string) (*points.Operation, error)

	// CreateOperation проверяет основание и проводит движение баллов. При точном повторе возвращает ID
	// прежней операции.
	CreateOperation(context.Context, points.CreateOperationParams) (int64, error)
}

type Service struct {
	Repo           Repository
	Now            func() time.Time
	Location       *time.Location
	Spring, Autumn string
}
