package postgres

import (
	"context"
	"time"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/service"
)

// Revoke удаляет все сессии пользователя в транзакции смены пароля.
func (t transaction) Revoke(ctx context.Context, id int64) error {
	const query = `
		DELETE FROM sessions
		WHERE user_id = $1
	`
	_, err := t.Exec(ctx, query, id)
	return err
}

// ValidSession повторно проверяет владельца и срок сессии перед завершением первого входа.
func (t transaction) ValidSession(ctx context.Context, id int64, key []byte, now time.Time) (bool, error) {
	var b bool
	const query = `
		SELECT EXISTS (
		    SELECT 1
		    FROM sessions
		    WHERE user_id = $1
		        AND token_hash = $2
		        AND expires_at > $3
		)
	`
	err := t.QueryRow(ctx, query, id, key, now).Scan(&b)

	return b, err
}

// AddSession сохраняет только хеш токена.
func (t transaction) AddSession(ctx context.Context, session service.NewSession) error {
	const query = `
		INSERT INTO sessions(token_hash, user_id, created_at, last_seen_at, expires_at)
		    VALUES ($1, $2, $3, $3, $4)
	`
	_, err := t.Exec(ctx, query, session.TokenHash, session.UserID, session.CreatedAt, session.ExpiresAt)
	return err
}

// Session получает профиль и действующие роли в одном снимке.
func (r Repository) Session(ctx context.Context, key []byte) (users.SessionState, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	var state users.SessionState
	profile := &state.Profile
	const query = `
		SELECT
		    u.id,
		    u.email,
		    u.full_name,
		    ARRAY (
		        SELECT r.code::text
		        FROM roles r
		        JOIN user_roles ur ON ur.role_id = r.id
		        WHERE ur.user_id = u.id
		        ORDER BY r.code
		    ),
		    st.id::text,
		    st.group_id::text,
		    t.id::text,
		    split_part(u.email, '@', 2) = split_part(d.value, ',', 1),
		    se.expires_at,
		    se.last_seen_at,
		    u.is_active,
		    (u.must_change_password OR u.consent_at IS NULL)
		FROM sessions se
		JOIN users u ON u.id = se.user_id
		LEFT JOIN students st ON st.id = u.id
		LEFT JOIN teachers t ON t.user_id = u.id
		JOIN parameters d ON d.code = 'email_domains'
		WHERE se.token_hash = $1
	`
	err := r.Pool.QueryRow(ctx, query, key).Scan(
		&profile.ID, &profile.Email, &profile.FullName, &profile.Roles,
		&profile.StudentID, &profile.GroupID, &profile.TeacherID, &profile.StudentDomain,
		&state.Expires, &state.LastSeen, &state.Active, &state.Pending,
	)
	return state, queryError(err)
}

// Touch продлевает активную сессию, только если её не продлил параллельный запрос.
func (r Repository) Touch(ctx context.Context, key []byte, now, expires time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const query = `
		UPDATE sessions
		SET
		    last_seen_at = $2,
		    expires_at = $3
		WHERE token_hash = $1
		    AND last_seen_at < $4
		    AND expires_at > $2
	`
	_, err := r.Pool.Exec(ctx, query, key, now, expires, now.Add(-time.Hour))
	return queryError(err)
}

// Logout удаляет одну сессию по хешу токена.
func (r Repository) Logout(ctx context.Context, key []byte) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const query = `
		DELETE FROM sessions
		WHERE token_hash = $1
	`
	_, err := r.Pool.Exec(ctx, query, key)
	return queryError(err)
}

// DropExpiredSessions использует время базы для очистки просроченных сессий.
func (r Repository) DropExpiredSessions(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	const query = `
		DELETE FROM sessions
		WHERE expires_at <= clock_timestamp()
	`
	_, err := r.Pool.Exec(ctx, query)
	return queryError(err)
}
