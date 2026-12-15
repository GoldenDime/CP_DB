package postgres_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/database"
	"github.com/goldendime/it_project/backend/internal/points/model"
	"github.com/goldendime/it_project/backend/internal/points/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/points/service"
)

// Тесты работают на временной базе с reference.sql под ролью приложения.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("BS_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL via tests/run-academic.sh")
	}

	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)
	return pool
}

func scalar(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}

	return id
}

func awardFixture(t *testing.T, pool *pgxpool.Pool) points.CreateOperationParams {
	t.Helper()
	const insertUser = `
		INSERT INTO users (email, full_name, password_hash, consent_at, consent_version)
		VALUES ($1, 'Тестовый пользователь', 'fixture', NOW(), 'v1')
		RETURNING id
	`
	suffix := uuid.NewString()[:12]

	student := scalar(t, pool, insertUser, "student-"+suffix+"@example.org")
	actor := scalar(t, pool, insertUser, "teacher-"+suffix+"@example.org")
	faculty := scalar(t, pool, `INSERT INTO faculties (name) VALUES ($1) RETURNING id`, suffix)
	group := scalar(t, pool, `
		INSERT INTO groups (number, course, faculty_id)
		VALUES ($1, 1, $2)
		RETURNING id
	`, suffix, faculty)
	scalar(t, pool, `INSERT INTO students (id, group_id) VALUES ($1, $2) RETURNING id`, student, group)

	teacher := scalar(t, pool, `
		INSERT INTO teachers (full_name, user_id)
		VALUES ('Тестовый преподаватель', $1)
		RETURNING id
	`, actor)
	subject := scalar(t, pool, `INSERT INTO subjects (name) VALUES ($1) RETURNING id`, suffix)

	// Группа и занятие записываются вместе, в том числе на версии схемы 9.
	var lesson int64
	err := database.Within(t.Context(), pool, database.Options{}, func(ctx context.Context, tx pgx.Tx) error {
		const query = `
			INSERT INTO lessons (lesson_date, kind, slot_no, teacher_id, subject_id)
			VALUES (CURRENT_DATE, 'lecture', 1, $1, $2)
			RETURNING id
		`

		if err := tx.QueryRow(ctx, query, teacher, subject).Scan(&lesson); err != nil {
			return err
		}

		_, err := tx.Exec(ctx, `INSERT INTO lesson_groups (lesson_id, group_id) VALUES ($1, $2)`, lesson, group)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	mark := scalar(t, pool, `
		INSERT INTO attendances (lesson_id, group_id, student_id, status)
		VALUES ($1, $2, $3, 'present')
		RETURNING id
	`, lesson, group, student)
	return points.CreateOperationParams{
		ActorID: actor, StudentID: student, Key: uuid.NewString(),
		Type: points.AttendanceAward, Amount: 10, AttendanceID: mark,
	}
}

func TestBP10_BP22_BP23_OperationRollbackReplayAndCompensation(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	award := awardFixture(t, pool)
	post := func(p points.CreateOperationParams) (int64, error) {
		var id int64
		err := database.Within(ctx, pool, database.Options{ActorID: p.ActorID}, func(ctx context.Context, tx pgx.Tx) error {
			writer := postgres.NewWriter(tx)
			if err := writer.LockKey(ctx, p.ActorID, p.Key); err != nil {
				return err
			}

			// Пропускаем предварительную блокировку только для проверки отказа
			// триггера при отсутствии баланса в первом вызове.
			if _, err := writer.LockBalance(ctx, p.StudentID); err != nil && !errors.Is(err, points.ErrMissing) {
				return err
			}

			var err error
			id, err = writer.CreateOperation(ctx, p)
			return err
		})
		return id, err
	}

	if _, err := post(award); database.SQLState(err) != "23503" {
		t.Fatalf("expected missing balance, got %v", err)
	}
	if count := scalar(t, pool, `SELECT COUNT(*) FROM operations WHERE student_id = $1`, award.StudentID); count != 0 {
		t.Fatal("operation survived failed ledger insert")
	}

	scalar(t, pool, `INSERT INTO balances (student_id) VALUES ($1) RETURNING student_id`, award.StudentID)
	id, err := post(award)
	if err != nil {
		t.Fatal(err)
	}

	if repeated, err := post(award); err != nil || repeated != id {
		t.Fatalf("replay = %d, %v", repeated, err)
	}

	duplicate := award
	duplicate.Key = uuid.NewString()
	if _, err := post(duplicate); !errors.Is(err, points.ErrInvalid) {
		t.Fatalf("duplicate award = %v", err)
	}

	repo := postgres.New(pool)
	reader := service.New(repo)
	if balance, err := reader.GetBalance(ctx, award.StudentID); err != nil || balance.Balance != 10 {
		t.Fatalf("after replay = %+v, %v", balance, err)
	}

	scalar(t, pool, `UPDATE attendances SET status = 'absent' WHERE id = $1 RETURNING id`, award.AttendanceID)
	reversal := award
	reversal.Type, reversal.Amount = points.AttendanceReversal, -award.Amount
	reversal.OriginalID, reversal.Key = id, uuid.NewString()
	reversalID, err := post(reversal)
	if err != nil {
		t.Fatal(err)
	}

	reversal.Key = uuid.NewString()
	if _, err := post(reversal); !errors.Is(err, points.ErrInvalid) {
		t.Fatalf("second reversal = %v", err)
	}

	history, err := reader.GetMovements(ctx, points.GetMovementsParams{
		StudentID: award.StudentID, Page: 1, Size: 1, Kind: "attendance",
	})
	if err != nil || history.Total != 2 || len(history.Items) != 1 || history.Items[0].ID != reversalID ||
		history.Items[0].Original == nil || *history.Items[0].Original != id {
		t.Fatalf("history = %+v, %v", history, err)
	}

	scalar(t, pool, `UPDATE balances SET value = -5 WHERE student_id = $1 RETURNING student_id`, award.StudentID)
	if changed, err := repo.CheckBalance(ctx, award.StudentID); err != nil || !changed {
		t.Fatalf("repair = %t, %v", changed, err)
	}
	if changed, err := repo.CheckBalance(ctx, award.StudentID); err != nil || changed {
		t.Fatalf("repeat check = %t, %v", changed, err)
	}
	if balance, err := reader.GetBalance(ctx, award.StudentID); err != nil || balance.Balance != 0 || balance.Checked == nil {
		t.Fatalf("checked balance = %+v, %v", balance, err)
	}
}
