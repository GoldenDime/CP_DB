package admin_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	admin "github.com/goldendime/it_project/backend/internal/admin/model"
	adminrepo "github.com/goldendime/it_project/backend/internal/admin/repository/postgres"
	adminsvc "github.com/goldendime/it_project/backend/internal/admin/service"
	model "github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/users/service"
)

type testMail struct {
	code string
}

func (m *testMail) Send(_ context.Context, _, _, code string, _ int) error {
	m.code = code
	return nil
}

type fixture struct {
	pool        *pgxpool.Pool
	users       *service.Service
	admin       *adminsvc.Service
	cfg         model.Config
	mail        *testMail
	domain, tag string
	adminID     int64
}

func suffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("BS_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL with reference seed and BS_TEST_DSN")
	}

	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)
	f := &fixture{
		tag:  suffix(),
		pool: pool,
		cfg:  model.Config{OTPSecret: suffix() + suffix(), ConsentVersion: "test-v1"},
		mail: &testMail{},
	}
	f.users = service.New(postgres.Repository{Pool: pool}, f.mail, f.cfg)

	f.admin = adminsvc.New(adminrepo.Repository{Pool: pool}, f.users)
	const domainsQuery = `
		SELECT
		    split_part(value, ',', 1)
		FROM parameters
		WHERE code = 'email_domains'
	`

	if err := pool.QueryRow(ctx, domainsQuery).Scan(&f.domain); err != nil {
		t.Fatal(err)
	}

	// Создаём администратора напрямую только в изолированной тестовой базе.
	const userQuery = `
		INSERT INTO users(full_name, email, password_hash, consent_at, consent_version)
		    VALUES ('Администратор Испытаний', $1, 'fixture', now(), 'test-v1')
		RETURNING id
	`

	if err := pool.QueryRow(ctx, userQuery, f.email("admin")).Scan(&f.adminID); err != nil {
		t.Fatal(err)
	}

	const roleQuery = `
		INSERT INTO user_roles(user_id, role_id)
		SELECT
		    $1,
		    id
		FROM roles
		WHERE code = 'admin'
	`

	if _, err := pool.Exec(ctx, roleQuery, f.adminID); err != nil {
		t.Fatal(err)
	}

	return f
}

func (f *fixture) email(prefix string) string { return prefix + "-" + f.tag + "@" + f.domain }

func (f *fixture) request(t *testing.T, email, purpose string) string {
	t.Helper()
	_, err := f.users.RequestCode(t.Context(), purpose, model.CodeRequest{Email: email, Consent: true})
	if err != nil {
		t.Fatal(err)
	}

	code := f.mail.code
	if len(code) != 6 {
		t.Fatalf("expected six digit code, got length %d", len(code))
	}

	return code
}

func (f *fixture) registration(t *testing.T, email, password string) (model.Registration, model.Session) {
	t.Helper()
	code := f.request(t, email, "registration")
	in := model.Registration{Email: email, Password: password, Code: code, FullName: "Студент Испытаний", Consent: true, Version: f.cfg.ConsentVersion}
	s, err := f.users.Register(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}

	return in, s
}

func requireError(t *testing.T, err error, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("want %v, got %v", want, err)
	}
}

func TestFT4AdminParameters(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	for _, kind := range []string{"teachers", "parameters", "audit", "time-slots"} {
		rows, err := f.admin.List(ctx, f.adminID, kind, admin.Filter{Limit: 10})
		if err != nil || len(rows) == 0 {
			t.Fatal(kind, err, len(rows))
		}
	}

	for _, c := range []struct{ key, value string }{
		{"points_per_lesson", "1"}, {"return_days", "14"}, {"code_window_minutes", "15"},
		{"email_domains", f.domain + ",staff." + f.domain},
	} {
		if err := f.admin.SetParameter(ctx, f.adminID, c.key, c.value); err != nil {
			t.Fatal(c, err)
		}
	}

	for _, c := range []struct{ key, value string }{
		{"points_per_lesson", "0"}, {"return_days", "-1"}, {"code_window_minutes", "61"},
		{"email_domains", f.domain + "," + f.domain}, {"email_domains", "broken domain"},
	} {
		requireError(t, f.admin.SetParameter(ctx, f.adminID, c.key, c.value), admin.ErrValidation)
	}
}

func TestFT5PromotionPreservesGroupIDs(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	faculties, err := f.users.Faculties(ctx)
	if err != nil || len(faculties) == 0 {
		t.Fatal("faculties", err)
	}

	const insertGroup = `
		INSERT INTO groups (number, course, faculty_id)
		    VALUES ($1, 1, $2)
		RETURNING id
	`
	first, second := f.tag+"-one", f.tag+"-two"
	mapping := []admin.GroupChange{{OldNumber: first, NewNumber: second, OldCourse: 1, NewCourse: 2}, {OldNumber: second, NewNumber: first, OldCourse: 1, NewCourse: 2}}
	for i := range mapping {
		if err := f.pool.QueryRow(ctx, insertGroup, mapping[i].OldNumber, faculties[0].ID).Scan(&mapping[i].ID); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 2; i++ {
		if err = f.admin.PromoteGroups(ctx, f.adminID, mapping, "Новый учебный год"); err != nil {
			t.Fatal(err)
		}
	}

	wrong := append([]admin.GroupChange(nil), mapping...)
	wrong[1].NewCourse = 3
	requireError(t, f.admin.PromoteGroups(ctx, f.adminID, wrong, "Повтор перенумерации"), admin.ErrGroupConflict)
}

func TestFT11TimeSlots(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	newSlot := admin.Slot{Number: 10, Start: "23:00", End: "23:20"}
	if err := f.admin.CreateSlot(ctx, f.adminID, newSlot); err != nil {
		t.Fatal(err)
	}

	requireError(t, f.admin.CreateSlot(ctx, f.adminID, newSlot), admin.ErrSlotExists)
	newSlot.Start = "23:05"
	if err := f.admin.UpdateSlot(ctx, f.adminID, newSlot); err != nil {
		t.Fatal(err)
	}

	used := admin.Slot{Number: 1, Start: "08:01", End: "08:59"}
	requireError(t, f.admin.UpdateSlot(ctx, f.adminID, used), admin.ErrSlotInUse)
	newSlot.End = "20:00"
	requireError(t, f.admin.UpdateSlot(ctx, f.adminID, newSlot), admin.ErrValidation)
}

func TestBP18FT10TeacherLink(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	guid := suffix()
	var teacher int64
	const insertTeacher = `
		INSERT INTO teachers(full_name, mai_code)
		    VALUES ('Сотрудник Испытаний', $1)
		RETURNING id
	`

	if err := f.pool.QueryRow(ctx, insertTeacher, guid).Scan(&teacher); err != nil {
		t.Fatal(err)
	}

	email := f.email("staff")
	_, s := f.registration(t, email, suffix())
	state, err := f.users.Authenticate(ctx, s.Token)
	if err != nil {
		t.Fatal(err)
	}

	id := state.Profile.ID
	link := admin.TeacherLink{TeacherID: teacher, UserID: id, Reason: "Связь расписания"}
	role := admin.RoleChange{UserID: id, Role: "teacher"}
	requireError(t, f.admin.BindTeacher(ctx, f.adminID, link), admin.ErrTeacherRoleRequired)

	if err = f.admin.GrantRole(ctx, f.adminID, role); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		if err = f.admin.BindTeacher(ctx, f.adminID, link); err != nil {
			t.Fatal(err)
		}
	}

	_, err = f.admin.TemporaryPassword(ctx, f.adminID, admin.TeacherAction{TeacherID: teacher, Reason: "Временный пароль"})
	requireError(t, err, admin.ErrOnboardingCompleted)
	state, err = f.users.Authenticate(ctx, s.Token)
	if err != nil || state.Profile.TeacherID == nil || *state.Profile.TeacherID != fmt.Sprint(teacher) {
		t.Fatal("missing teacher link", err)
	}

	if err = f.admin.RevokeRole(ctx, f.adminID, role); err != nil {
		t.Fatal(err)
	}

	state, err = f.users.Authenticate(ctx, s.Token)
	if err != nil || state.Profile.TeacherID != nil {
		t.Fatal("teacher link retained", err)
	}
}

func TestAdminReportsMaterializedRefreshAndAuditAction(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	period := admin.ReportQuery{From: today.AddDate(0, -2, 0), To: today.AddDate(0, 0, 1), Limit: 50}

	rows, err := f.admin.Report(ctx, f.adminID, adminsvc.ReportSemester, period)
	if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0]), `"attendance_pct"`) {
		t.Fatal("semester", err, len(rows))
	}

	ranking := period
	ranking.MinMarks = 1
	if _, err = f.admin.Report(ctx, f.adminID, adminsvc.ReportGroupRanking, ranking); err != nil {
		t.Fatal("ranking", err)
	}

	at, err := f.admin.RefreshAttendance(ctx, f.adminID)
	if err != nil || at.IsZero() {
		t.Fatal("refresh", err, at)
	}

	monthly := period
	monthly.Sort, monthly.Desc = "rate_pct", true
	rows, err = f.admin.Report(ctx, f.adminID, adminsvc.ReportAttendanceMonthly, monthly)
	if err != nil {
		t.Fatal("monthly", err)
	}

	previous := 101.0
	for _, row := range rows {
		var item struct {
			Rate float64 `json:"rate_pct"`
		}
		if err := json.Unmarshal(row, &item); err != nil {
			t.Fatal(err)
		}
		if item.Rate > previous {
			t.Fatalf("monthly report is not sorted by rate_pct desc: %s", row)
		}

		previous = item.Rate
	}

	// При размере страницы 1 на второй странице должна быть вторая строка исходного списка.
	if len(rows) >= 2 {
		page := monthly
		page.Limit, page.Offset = 1, 1
		second, err := f.admin.Report(ctx, f.adminID, adminsvc.ReportAttendanceMonthly, page)
		if err != nil || len(second) != 1 || string(second[0]) != string(rows[1]) {
			t.Fatalf("page 2 of size 1: %v, %s, want %s", err, second, rows[1])
		}
	}

	// После фильтрации все строки должны относиться к одной группе.
	var first struct {
		GroupID string `json:"group_id"`
	}
	if len(rows) > 0 {
		if err := json.Unmarshal(rows[0], &first); err != nil {
			t.Fatal(err)
		}

		filtered := monthly
		if _, err := fmt.Sscan(first.GroupID, &filtered.GroupID); err != nil || filtered.GroupID == 0 {
			t.Fatalf("group id %q: %v", first.GroupID, err)
		}

		only, err := f.admin.Report(ctx, f.adminID, adminsvc.ReportAttendanceMonthly, filtered)
		if err != nil || len(only) == 0 {
			t.Fatal("group filter", err, len(only))
		}

		for _, row := range only {
			if !strings.Contains(string(row), `"group_id": "`+first.GroupID+`"`) && !strings.Contains(string(row), `"group_id":"`+first.GroupID+`"`) {
				t.Fatalf("group filter returned %s", row)
			}
		}
	}

	bad := period
	bad.To = bad.From
	_, err = f.admin.Report(ctx, f.adminID, adminsvc.ReportSemester, bad)
	requireError(t, err, admin.ErrValidation)
	bad = period
	bad.Sort = "student_name"
	_, err = f.admin.Report(ctx, f.adminID, adminsvc.ReportAttendanceMonthly, bad)
	requireError(t, err, admin.ErrValidation)

	rows, err = f.admin.List(ctx, f.adminID, "audit", admin.Filter{Action: "INSERT", Limit: 20})
	if err != nil || len(rows) == 0 {
		t.Fatal("audit", err, len(rows))
	}

	for _, row := range rows {
		if !strings.Contains(string(row), `"action": "INSERT"`) && !strings.Contains(string(row), `"action":"INSERT"`) {
			t.Fatalf("audit filter returned %s", row)
		}
	}

	_, err = f.admin.List(ctx, f.adminID, "audit", admin.Filter{Action: "TRUNCATE", Limit: 20})
	requireError(t, err, admin.ErrValidation)
}
