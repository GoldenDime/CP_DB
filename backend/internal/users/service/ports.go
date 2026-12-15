package service

import (
	"context"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
)

// Repository открывает транзакцию и обслуживает одиночные запросы вне неё.
// Повторимый участок Within получает контекст конкретной попытки.
type Repository interface {
	// Within выполняет функцию в транзакции с ID пользователя для аудита. При ошибке откатывает
	// изменения.
	Within(context.Context, int64, func(context.Context, Tx) error) error

	// FindUser ищет учётную запись по нормализованному адресу почты без блокировки.
	FindUser(context.Context, string) (users.User, error)

	// UserByID загружает учётную запись по ID пользователя.
	UserByID(context.Context, int64) (users.User, error)

	// Session по хешу токена загружает сессию, профиль и роли пользователя в одном снимке базы.
	Session(context.Context, []byte) (users.SessionState, error)

	// Touch продлевает срок сессии, если её ещё не продлил параллельный запрос.
	Touch(context.Context, []byte, time.Time, time.Time) error

	// Logout завершает одну сессию по хешу токена.
	Logout(context.Context, []byte) error

	// Faculties возвращает справочник факультетов для выбора группы.
	Faculties(context.Context) ([]users.Faculty, error)

	// Groups возвращает группы с учётом фильтров по факультету и курсу.
	Groups(context.Context, int, int) ([]users.Group, error)
}

// Tx объединяет запросы, которым нужны общие блокировки и единая фиксация.
type Tx interface {
	codeStore
	userStore
	sessionStore
	enrollmentStore
}

type codeStore interface {
	// CodeMinutes читает срок действия кода подтверждения в минутах.
	CodeMinutes(context.Context) (int, error)

	// LockCode блокирует запись кода для конкретной почты и цели, чтобы два запроса не погасили его
	// одновременно.
	LockCode(context.Context, users.CodeKey) (users.Code, error)

	// CreateCode сохраняет первый код. Возвращает false, если запись для этой почты и цели уже есть.
	CreateCode(context.Context, users.CodeKey, users.Code) (bool, error)

	// Reissue заменяет код и сбрасывает его счётчик ошибок, сохраняя общее окно неудачных попыток.
	Reissue(context.Context, users.CodeKey, users.Code) error

	// RecordFailure сохраняет число неверных вводов кода и состояние окна попыток.
	RecordFailure(context.Context, users.CodeKey, users.Code) error

	// Consume отмечает время использования кода, чтобы его нельзя было предъявить повторно.
	Consume(context.Context, users.CodeKey, time.Time) error
}

type userStore interface {
	// Domains возвращает список разрешённых почтовых доменов.
	Domains(context.Context) ([]string, error)

	// FindUser ищет учётную запись по нормализованному адресу почты без блокировки.
	FindUser(context.Context, string) (users.User, error)

	// LockUser находит пользователя по ID и блокирует запись до конца транзакции.
	LockUser(context.Context, int64) (users.User, error)

	// LockUserByEmail находит пользователя по почте и блокирует запись до конца транзакции.
	LockUserByEmail(context.Context, string) (users.User, error)

	// InsertUser создаёт учётную запись вместе с данными о согласии и возвращает ID пользователя.
	InsertUser(context.Context, NewUser) (int64, error)

	// SetActor задаёт автора последующих записей аудита только для текущей транзакции.
	SetActor(context.Context, int64) error

	// SetPassword заменяет хеш пароля пользователя.
	SetPassword(context.Context, int64, string) error

	// SetOnboarding заменяет временный пароль преподавателя и фиксирует согласие при первом входе.
	SetOnboarding(context.Context, FirstLogin) error
}

// NewUser содержит данные для сохранения аккаунта вместе с согласием.
type NewUser struct {
	Email          string
	PasswordHash   string
	FullName       string
	ConsentVersion string
	ConsentAt      time.Time
}

// FirstLogin заменяет временный пароль и фиксирует принятое согласие.
type FirstLogin struct {
	UserID         int64
	PasswordHash   string
	ConsentVersion string
	ConsentAt      time.Time
}

type sessionStore interface {
	// Revoke завершает все сессии пользователя.
	Revoke(context.Context, int64) error

	// ValidSession проверяет владельца и срок действия сессии перед завершением первого входа.
	ValidSession(context.Context, int64, []byte, time.Time) (bool, error)

	// AddSession сохраняет хеш токена, владельца и срок действия новой сессии.
	AddSession(context.Context, NewSession) error
}

type NewSession struct {
	UserID    int64
	TokenHash []byte
	CreatedAt time.Time
	ExpiresAt time.Time
}

type enrollmentStore interface {
	// LockRoster блокирует изменение состава групп на время зачисления и ждёт завершения сдачи
	// ведомостей.
	LockRoster(context.Context) error

	// StudentGroup возвращает ID группы студента или ErrMissing, если профиль студента ещё не создан.
	StudentGroup(context.Context, int64) (int, error)

	// Enroll создаёт профиль студента в выбранной группе и открывает нулевой баланс.
	Enroll(context.Context, int64, int) error
}

type Mailer interface {
	// Send отправляет на почту код для указанной цели и сообщает срок его действия.
	Send(ctx context.Context, email, purpose, code string, minutes int) error
}
