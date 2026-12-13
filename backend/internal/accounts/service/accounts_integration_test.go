package service_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	admin "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
	adminrepo "github.com/goldendime/it_project/backend/internal/accounts/admin/repository"
	adminsvc "github.com/goldendime/it_project/backend/internal/accounts/admin/service"
	model "github.com/goldendime/it_project/backend/internal/accounts/pkg"
	"github.com/goldendime/it_project/backend/internal/accounts/repository"
	"github.com/goldendime/it_project/backend/internal/accounts/service"
)

type memoryMail struct {
	mu         sync.Mutex
	sent       map[string]string
	deliveries int
	err        error
}

func (m *memoryMail) Send(_ context.Context, email, purpose, code string, _ int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent[purpose+" "+email] = code
	m.deliveries++
	return nil
}
func (m *memoryMail) code(email, purpose string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sent[purpose+" "+email]
}

type fixture struct {
	pool        *pgxpool.Pool
	account     *service.Service
	admin       *adminsvc.Service
	cfg         model.Config
	mail        *memoryMail
	domain, tag string
	adminID     int64
}

func suffix() string { var b [8]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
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
	f := &fixture{tag: suffix(), pool: pool, cfg: model.Config{OTPSecret: suffix() + suffix(), ConsentVersion: "test-v1"}, mail: &memoryMail{sent: map[string]string{}}}
	f.account = service.New(repository.Repository{Pool: pool}, f.mail, f.cfg)
	f.admin = adminsvc.New(adminrepo.Repository{Pool: pool}, f.account)
	const domainsQuery = `
		SELECT
		    split_part(value, ',', 1)
		FROM parameters
		WHERE code = 'email_domains'
	`
	if err := pool.QueryRow(ctx, domainsQuery).Scan(&f.domain); err != nil {
		t.Fatal(err)
	}
	// Simulate the technical bootstrap of the administrator explicitly in the isolated fixture.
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
	_, err := f.account.RequestCode(t.Context(), purpose, model.CodeRequest{Email: email, Consent: true})
	if err != nil {
		t.Fatal(err)
	}
	code := f.mail.code(email, purpose)
	if len(code) != 6 {
		t.Fatalf("expected six digit code, got length %d", len(code))
	}
	return code
}
func (f *fixture) registration(t *testing.T, email, password string) (model.Registration, model.Session) {
	t.Helper()
	code := f.request(t, email, "registration")
	in := model.Registration{Email: email, Password: password, Code: code, FullName: "Студент Испытаний", Consent: true, Version: f.cfg.ConsentVersion}
	s, err := f.account.Register(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return in, s
}
func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	var x *model.Error
	if !errors.As(err, &x) || x.Code != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}
func TestFT1SR01CodeBudgetConcurrentRegistrationAndRollback(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()

	// BA-REG-03: an occupied MAI address is rejected before sending a new code.
	occupiedEmail := f.email("already-registered")
	const occupiedUser = `
		INSERT INTO users(full_name, email, password_hash, consent_at, consent_version)
		VALUES ('Уже зарегистрированный студент', $1, 'fixture', now(), 'test-v1')
	`
	if _, err := f.pool.Exec(ctx, occupiedUser, occupiedEmail); err != nil {
		t.Fatal(err)
	}
	deliveriesBefore := f.mail.deliveries
	_, err := f.account.RequestCode(ctx, "registration", model.CodeRequest{Email: occupiedEmail, Consent: true})
	assertCode(t, err, "email_taken")
	if f.mail.deliveries != deliveriesBefore {
		t.Fatal("registration code was sent to an already registered email")
	}

	email := f.email("otp")
	start := make(chan struct{})
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			_, err := f.account.RequestCode(ctx, "registration", model.CodeRequest{Email: email, Consent: true})
			done <- err
		}()
	}
	close(start)
	n := 0
	for i := 0; i < 2; i++ {
		if e := <-done; e == nil {
			n++
		} else {
			assertCode(t, e, "code_resend_too_soon")
		}
	}
	if n != 1 || f.mail.deliveries != 1 {
		t.Fatalf("accepted/sent=%d/%d", n, f.mail.deliveries)
	}
	in := model.Registration{Email: email, Password: suffix(), Code: "000000", FullName: "Студент Испытаний", Version: f.cfg.ConsentVersion, Consent: true}
	if in.Code == f.mail.code(email, "registration") {
		in.Code = "111111"
	}
	for i := 0; i < 4; i++ {
		_, err := f.account.Register(ctx, in)
		assertCode(t, err, "code_invalid")
	}
	const advanceIssue = `
		UPDATE auth_codes
		SET
		    issued_at = issued_at - interval '65 seconds'
		WHERE email = $1
		    AND purpose = 'registration'
	`
	if _, err := f.pool.Exec(ctx, advanceIssue, email); err != nil {
		t.Fatal(err)
	}
	actual := f.request(t, email, "registration")
	if actual == in.Code {
		in.Code = "222222"
	}
	_, err = f.account.Register(ctx, in)
	assertCode(t, err, "code_attempts_exceeded")
	// New service instance shares the persistent limit.
	f.account = service.New(repository.Repository{Pool: f.pool}, f.mail, f.cfg)
	in.Code = actual
	_, err = f.account.Register(ctx, in)
	assertCode(t, err, "code_attempts_exceeded")
	const advanceWindow = `
		UPDATE auth_codes
		SET
		    failure_window_start = now() - interval '16 minutes',
		    failure_window_end = now() - interval '1 minute'
		WHERE email = $1
		    AND purpose = 'registration'
	`
	if _, err = f.pool.Exec(ctx, advanceWindow, email); err != nil {
		t.Fatal(err)
	}
	in.Version = "obsolete"
	_, err = f.account.Register(ctx, in)
	assertCode(t, err, "consent_version_changed")
	in.Version = f.cfg.ConsentVersion
	start = make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() { <-start; _, err := f.account.Register(ctx, in); done <- err }()
	}
	close(start)
	n = 0
	for i := 0; i < 2; i++ {
		if err := <-done; err == nil {
			n++
		} else {
			assertCode(t, err, "code_invalid")
		}
	}
	if n != 1 {
		t.Fatalf("registered %d times", n)
	}
	var consumed, cleared bool
	var count int
	const check = `
		SELECT
		    consumed_at IS NOT NULL,
		    code_mac = decode(repeat('00', 32), 'hex'),
		    window_failures
		FROM auth_codes
		WHERE email = $1
		    AND purpose = 'registration'
	`
	if err := f.pool.QueryRow(ctx, check, email).Scan(&consumed, &cleared, &count); err != nil || !consumed || !cleared || count != 5 {
		t.Fatalf("retention: %t/%t/%d err=%v", consumed, cleared, count, err)
	}
	// A DB failure after verifying the OTP rolls back the consumption.
	email = f.email("rollback")
	in.Email = email
	in.Code = f.request(t, email, "registration")
	const collision = `
		INSERT INTO users(full_name, email, password_hash, consent_at, consent_version)
		    VALUES ('Пользователь Испытаний', $1, 'fixture', now(), 'test-v1')
	`
	if _, err = f.pool.Exec(ctx, collision, email); err != nil {
		t.Fatal(err)
	}
	_, err = f.account.Register(ctx, in)
	assertCode(t, err, "email_taken")
	const inspect = `
		SELECT
		    consumed_at IS NULL
		FROM auth_codes
		WHERE email = $1
		    AND purpose = 'registration'
	`
	if err = f.pool.QueryRow(ctx, inspect, email).Scan(&cleared); err != nil || !cleared {
		t.Fatal("valid code lost after rollback", err)
	}
}
func TestFT2FT5FT9SessionProfileAdminAndGroup(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	email := f.email("learner")
	pw := suffix()
	_, session := f.registration(t, email, pw)
	state, err := f.account.Authenticate(ctx, session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if state.Pending || state.Profile.StudentID != nil || !state.Profile.StudentDomain {
		t.Fatal("unexpected initial profile")
	}
	faculties, err := f.account.Faculties(ctx)
	if err != nil || len(faculties) == 0 {
		t.Fatal("faculties", err)
	}
	groups, err := f.account.Groups(ctx, 0, 0)
	if err != nil || len(groups) < 2 {
		t.Fatal("requires demo groups", err)
	}
	enrolled, err := f.account.Enroll(ctx, state.Profile, groups[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.account.Enroll(ctx, state.Profile, groups[1].ID)
	assertCode(t, err, "student_exists")
	if err = f.admin.Move(ctx, f.adminID, enrolled.StudentID, groups[1].ID, "Перевод по заявлению"); err != nil {
		t.Fatal(err)
	}
	if err = f.admin.Role(ctx, f.adminID, enrolled.StudentID, "shop", true); err != nil {
		t.Fatal(err)
	}
	if err = f.admin.Role(ctx, enrolled.StudentID, enrolled.StudentID, "teacher", true); err == nil {
		t.Fatal("non-admin granted role")
	}
	assertCode(t, f.admin.Role(ctx, f.adminID, enrolled.StudentID, "admin", true), "forbidden")
	state, err = f.account.Authenticate(ctx, session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Profile.Roles) != 1 || state.Profile.Roles[0] != "shop" || *state.Profile.GroupID != fmt.Sprint(groups[1].ID) {
		t.Fatal("stale authorization or group", state.Profile)
	}
	if err = f.admin.Role(ctx, f.adminID, enrolled.StudentID, "shop", false); err != nil {
		t.Fatal(err)
	}
	state, err = f.account.Authenticate(ctx, session.Token)
	if err != nil || len(state.Profile.Roles) != 0 {
		t.Fatal("revocation", err)
	}
	if verdict, err := f.admin.List(ctx, enrolled.StudentID, "users", admin.Filter{Limit: 10}); err == nil || len(verdict) > 0 {
		t.Fatal("administrative read granted to a student")
	}
	rows, err := f.admin.List(ctx, f.adminID, "users", admin.Filter{Search: email, Limit: 100})
	if err != nil || len(rows) != 1 {
		t.Fatalf("admin list %d %v", len(rows), err)
	}
	rows, err = f.admin.List(ctx, f.adminID, "audit", admin.Filter{Table: "users", Record: model.ID(enrolled.StudentID), Limit: 100})
	if err != nil || len(rows) == 0 {
		t.Fatal("audit", err)
	}
	for _, row := range rows {
		if strings.Contains(string(row), email) || strings.Contains(string(row), state.Profile.FullName) {
			t.Fatal("sensitive field in audit")
		}
	}
	if err = f.admin.Anonymize(ctx, f.adminID, enrolled.StudentID, "Обработка запроса"); err == nil {
		t.Fatal("anonymized active account")
	}
	if err = f.admin.Deactivate(ctx, f.adminID, enrolled.StudentID, "Окончание обучения"); err != nil {
		t.Fatal(err)
	}
	_, err = f.account.Authenticate(ctx, session.Token)
	assertCode(t, err, "session_expired")
	if err = f.admin.Anonymize(ctx, f.adminID, enrolled.StudentID, "Обработка запроса"); err != nil {
		t.Fatal(err)
	}
	if err = f.admin.Anonymize(ctx, f.adminID, enrolled.StudentID, "Обработка запроса"); err != nil {
		t.Fatal(err)
	}
}

type pauseLogin struct {
	service.Repository
	entered, proceed chan struct{}
}

func (p pauseLogin) Within(ctx context.Context, id int64, fn func(service.Tx) error) error {
	// Login calls Within after validating the old hash and before locking users.
	close(p.entered)
	<-p.proceed
	return p.Repository.Within(ctx, id, fn)
}
func TestSR07ParallelLoginRevokedByResetDeactivateOnboardingAndReissue(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	for _, scenario := range []string{"reset", "deactivate", "onboarding", "reissue"} {
		t.Run(scenario, func(t *testing.T) {
			pw := suffix()
			email := f.email(scenario)
			var id int64
			var session model.Session
			var teacherID int64
			if scenario == "onboarding" || scenario == "reissue" {
				guid := suffix()
				const insert = `
					INSERT INTO teachers(full_name, mai_code)
					    VALUES ('Преподаватель Испытаний', $1)
					RETURNING id
				`
				if err := f.pool.QueryRow(ctx, insert, guid).Scan(&teacherID); err != nil {
					t.Fatal(err)
				}
				result, err := f.admin.CreateTeacher(ctx, f.adminID, admin.NewTeacher{GUID: guid, Email: email, Name: "Преподаватель Испытаний"})
				if err != nil {
					t.Fatal(err)
				}
				pw, id = result.Password, result.UserID
				result, err = f.admin.CreateTeacher(ctx, f.adminID, admin.NewTeacher{GUID: guid, Email: email, Name: "Преподаватель Испытаний"})
				if err != nil || result.Password != "" || id != result.UserID {
					t.Fatal("repeated provisioning", err)
				}
				session, err = f.account.Login(ctx, model.Credentials{Email: email, Password: pw}, "fixture")
				if err == nil && scenario == "onboarding" {
					_, sameErr := f.account.Onboard(ctx, id, session.Token, model.Onboarding{Password: pw, Consent: true, Version: f.cfg.ConsentVersion})
					assertCode(t, sameErr, "validation_failed")
				}
				if err != nil || !session.Onboarding {
					t.Fatal("temporary login", err)
				}
				_, err = f.account.RequestCode(ctx, "password_reset", model.CodeRequest{Email: email})
				if err != nil || f.mail.code(email, "password_reset") != "" {
					t.Fatal("pending teacher received reset code", err)
				}
			} else {
				_, session = f.registration(t, email, pw)
				state, err := f.account.Authenticate(ctx, session.Token)
				if err != nil {
					t.Fatal(err)
				}
				id = state.Profile.ID
			}
			gate := pauseLogin{Repository: repository.Repository{Pool: f.pool}, entered: make(chan struct{}), proceed: make(chan struct{})}
			stale := service.New(gate, f.mail, f.cfg)
			done := make(chan error, 1)
			go func() {
				_, err := stale.Login(ctx, model.Credentials{Email: email, Password: pw}, "fixture")
				done <- err
			}()
			<-gate.entered
			newpw := suffix()
			var err error
			switch scenario {
			case "reset":
				code := f.request(t, email, "password_reset")
				err = f.account.Reset(ctx, model.Reset{Email: email, Code: code, Password: newpw})
			case "deactivate":
				err = f.admin.Deactivate(ctx, f.adminID, id, "Закрытие доступа")
			case "onboarding":
				_, err = f.account.Onboard(ctx, id, session.Token, model.Onboarding{Password: newpw, Consent: true, Version: f.cfg.ConsentVersion})
			case "reissue":
				var result admin.Provisioned
				result, err = f.admin.TemporaryPassword(ctx, f.adminID, teacherID, "Замена временного пароля")
				newpw = result.Password
			}
			close(gate.proceed)
			if err != nil {
				t.Fatal(err)
			}
			err = <-done
			if scenario == "deactivate" {
				assertCode(t, err, "account_disabled")
			} else {
				assertCode(t, err, "invalid_credentials")
			}
			_, err = f.account.Authenticate(ctx, session.Token)
			assertCode(t, err, "session_expired")
			if scenario != "deactivate" {
				s, err := f.account.Login(ctx, model.Credentials{Email: email, Password: newpw}, "fixture")
				if err != nil || s.Onboarding != (scenario == "reissue") {
					t.Fatal("new password", err)
				}
			}
		})
	}
}
func TestOT07MailFailureRetainsIntervalAndNeutralRecovery(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	email := f.email("failed")
	f.mail.err = errors.New("mail offline")
	_, err := f.account.RequestCode(ctx, "registration", model.CodeRequest{Email: email, Consent: true})
	assertCode(t, err, "mail_unavailable")
	f.mail.err = nil
	_, err = f.account.RequestCode(ctx, "registration", model.CodeRequest{Email: email, Consent: true})
	assertCode(t, err, "code_resend_too_soon")
	sent, err := f.account.RequestCode(ctx, "password_reset", model.CodeRequest{Email: f.email("unknown")})
	if err != nil || sent.NextRetry.Before(time.Now()) || f.mail.deliveries != 0 {
		t.Fatal("neutral response", err)
	}
}

func TestFT4FT10AdminParametersSlotsPromotionAndTeacherLink(t *testing.T) {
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
		if err := f.admin.Parameter(ctx, f.adminID, c.key, c.value); err != nil {
			t.Fatal(c, err)
		}
	}
	for _, c := range []struct{ key, value string }{
		{"points_per_lesson", "0"}, {"return_days", "-1"}, {"code_window_minutes", "61"},
		{"email_domains", f.domain + "," + f.domain}, {"email_domains", "broken domain"},
	} {
		assertCode(t, f.admin.Parameter(ctx, f.adminID, c.key, c.value), "validation_failed")
	}
	faculties, err := f.account.Faculties(ctx)
	if err != nil {
		t.Fatal(err)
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
		if err = f.admin.Promote(ctx, f.adminID, mapping, "Новый учебный год"); err != nil {
			t.Fatal(err)
		}
	}
	wrong := append([]admin.GroupChange(nil), mapping...)
	wrong[1].NewCourse = 3
	assertCode(t, f.admin.Promote(ctx, f.adminID, wrong, "Повтор перенумерации"), "group_mapping_conflict")
	newSlot := admin.Slot{Number: 10, Start: "23:00", End: "23:20"}
	if err = f.admin.Slot(ctx, f.adminID, newSlot, true); err != nil {
		t.Fatal(err)
	}
	assertCode(t, f.admin.Slot(ctx, f.adminID, newSlot, true), "slot_exists")
	newSlot.Start = "23:05"
	if err = f.admin.Slot(ctx, f.adminID, newSlot, false); err != nil {
		t.Fatal(err)
	}
	used := admin.Slot{Number: 1, Start: "08:01", End: "08:59"}
	assertCode(t, f.admin.Slot(ctx, f.adminID, used, false), "slot_in_use")
	newSlot.End = "20:00"
	assertCode(t, f.admin.Slot(ctx, f.adminID, newSlot, false), "validation_failed")
	guid := suffix()
	var teacher int64
	const insertTeacher = `
		INSERT INTO teachers(full_name, mai_code)
		    VALUES ('Сотрудник Испытаний', $1)
		RETURNING id
	`
	if err = f.pool.QueryRow(ctx, insertTeacher, guid).Scan(&teacher); err != nil {
		t.Fatal(err)
	}
	email := f.email("staff")
	_, s := f.registration(t, email, suffix())
	state, err := f.account.Authenticate(ctx, s.Token)
	if err != nil {
		t.Fatal(err)
	}
	id := state.Profile.ID
	assertCode(t, f.admin.Bind(ctx, f.adminID, teacher, id, "Связь расписания"), "teacher_role_required")
	if err = f.admin.Role(ctx, f.adminID, id, "teacher", true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = f.admin.Bind(ctx, f.adminID, teacher, id, "Связь расписания"); err != nil {
			t.Fatal(err)
		}
	}
	_, err = f.admin.TemporaryPassword(ctx, f.adminID, teacher, "Временный пароль")
	assertCode(t, err, "onboarding_completed")
	state, err = f.account.Authenticate(ctx, s.Token)
	if err != nil || *state.Profile.TeacherID != fmt.Sprint(teacher) {
		t.Fatal("missing teacher link", err)
	}
	if err = f.admin.Role(ctx, f.adminID, id, "teacher", false); err != nil {
		t.Fatal(err)
	}
	state, err = f.account.Authenticate(ctx, s.Token)
	if err != nil || state.Profile.TeacherID != nil {
		t.Fatal("teacher link retained", err)
	}
}

func TestFT2BP18LoginRateLimitsAndPurposeSeparation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	email := f.email("rate")
	password := suffix()
	in, s := f.registration(t, email, password)
	credential := model.Credentials{Email: email, Password: "incorrect-" + suffix()}
	for i := 1; i <= 5; i++ {
		_, err := f.account.Login(ctx, credential, "test ip")
		if i < 5 {
			assertCode(t, err, "invalid_credentials")
		} else {
			assertCode(t, err, "login_locked")
		}
	}
	credential.Password = password
	_, err := f.account.Login(ctx, credential, "test ip")
	assertCode(t, err, "login_locked")
	err = f.account.Reset(ctx, model.Reset{Email: email, Code: in.Code, Password: suffix()})
	assertCode(t, err, "code_invalid")
	if err = f.account.Logout(ctx, s.Token); err != nil {
		t.Fatal(err)
	}
	_, err = f.account.Authenticate(ctx, s.Token)
	assertCode(t, err, "session_expired")
	_, err = f.account.Authenticate(ctx, "not a session")
	assertCode(t, err, "unauthenticated")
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

	// Pagination: the second page of size one is the second row of the full sorted list.
	if len(rows) >= 2 {
		page := monthly
		page.Limit, page.Offset = 1, 1
		second, err := f.admin.Report(ctx, f.adminID, adminsvc.ReportAttendanceMonthly, page)
		if err != nil || len(second) != 1 || string(second[0]) != string(rows[1]) {
			t.Fatalf("page 2 of size 1: %v, %s, want %s", err, second, rows[1])
		}
	}
	// Filter by group keeps only that group's rows.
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
	assertCode(t, err, "validation_failed")
	bad = period
	bad.Sort = "student_name"
	_, err = f.admin.Report(ctx, f.adminID, adminsvc.ReportAttendanceMonthly, bad)
	assertCode(t, err, "validation_failed")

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
	assertCode(t, err, "validation_failed")
}
