package postgres

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/service"
)

func scanUser(row pgx.Row) (users.User, error) {
	var u users.User
	err := row.Scan(&u.ID, &u.Hash, &u.Active, &u.Pending)
	return u, queryError(err)
}

// UserByID читает исходный хеш перед сменой временного пароля.
func (r Repository) UserByID(ctx context.Context, id int64) (users.User, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		    (must_change_password OR consent_at IS NULL)
		FROM users
		WHERE id = $1
	`
	return scanUser(r.Pool.QueryRow(ctx, query, id))
}

type queryer interface {
	// QueryRow выполняет запрос одной строки. Ошибка чтения возвращается при вызове Scan.
	QueryRow(context.Context, string, ...any) pgx.Row
}

func findUser(ctx context.Context, q queryer, email string) (users.User, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		    (must_change_password OR consent_at IS NULL)
		FROM users
		WHERE email = $1
	`
	return scanUser(q.QueryRow(ctx, query, email))
}

// FindUser ищет аккаунт по нормализованной почте без блокировки.
func (r Repository) FindUser(ctx context.Context, email string) (users.User, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	return findUser(ctx, r.Pool, email)
}

// FindUser ищет аккаунт по нормализованной почте без блокировки.
func (t transaction) FindUser(ctx context.Context, email string) (users.User, error) {
	return findUser(ctx, t, email)
}

// LockUser читает актуальный хеш и удерживает пользователя до конца транзакции.
func (t transaction) LockUser(ctx context.Context, id int64) (users.User, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		    (must_change_password OR consent_at IS NULL)
		FROM users
		WHERE id = $1
		FOR UPDATE
	`
	return scanUser(t.QueryRow(ctx, query, id))
}

// LockUserByEmail блокирует пользователя при сбросе пароля.
func (t transaction) LockUserByEmail(ctx context.Context, email string) (users.User, error) {
	const query = `
		SELECT
		    id,
		    password_hash,
		    is_active,
		    (must_change_password OR consent_at IS NULL)
		FROM users
		WHERE email = $1
		FOR UPDATE
	`
	return scanUser(t.QueryRow(ctx, query, email))
}

// InsertUser сохраняет хеш и принятое согласие, возвращает идентификатор пользователя.
func (t transaction) InsertUser(ctx context.Context, user service.NewUser) (int64, error) {
	var id int64
	const query = `
		INSERT INTO users(email, password_hash, full_name, consent_at, consent_version)
		    VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`
	err := t.QueryRow(ctx, query, user.Email, user.PasswordHash, user.FullName,
		user.ConsentAt, user.ConsentVersion).Scan(&id)
	return id, err
}

// SetActor указывает автора аудита, когда он стал известен только после проверки кода.
func (t transaction) SetActor(ctx context.Context, id int64) error {
	const query = `
		SELECT set_config('app.user_id', $1, TRUE)
	`
	_, err := t.Exec(ctx, query, strconv.FormatInt(id, 10))
	return err
}

// SetPassword заменяет хеш пароля заблокированного пользователя.
func (t transaction) SetPassword(ctx context.Context, id int64, hash string) error {
	const query = `
		UPDATE users
		SET
		    password_hash = $2
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, id, hash)
	return err
}

// SetOnboarding одной записью меняет пароль и подтверждает согласие преподавателя.
func (t transaction) SetOnboarding(ctx context.Context, in service.FirstLogin) error {
	const query = `
		UPDATE users
		SET
		    password_hash = $2,
		    must_change_password = FALSE,
		    consent_at = $3,
		    consent_version = $4
		WHERE id = $1
	`
	_, err := t.Exec(ctx, query, in.UserID, in.PasswordHash, in.ConsentAt, in.ConsentVersion)
	return err
}
