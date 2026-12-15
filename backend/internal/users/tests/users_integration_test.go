package users_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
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
	users       *service.Service
	admin       *adminsvc.Service
	cfg         model.Config
	mail        *memoryMail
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
		mail: &memoryMail{sent: map[string]string{}},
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
	s, err := f.users.Register(t.Context(), in)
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

	// BA-REG-03. Для занятой почты письмо не отправляется.
	occupiedEmail := f.email("already-registered")
	const occupiedUser = `
		INSERT INTO users(full_name, email, password_hash, consent_at, consent_version)
		VALUES ('Уже зарегистрированный студент', $1, 'fixture', now(), 'test-v1')
	`

	if _, err := f.pool.Exec(ctx, occupiedUser, occupiedEmail); err != nil {
		t.Fatal(err)
	}

	deliveriesBefore := f.mail.deliveries
	_, err := f.users.RequestCode(ctx, "registration", model.CodeRequest{Email: occupiedEmail, Consent: true})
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
			_, err := f.users.RequestCode(ctx, "registration", model.CodeRequest{Email: email, Consent: true})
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
		_, err := f.users.Register(ctx, in)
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

	_, err = f.users.Register(ctx, in)
	assertCode(t, err, "code_attempts_exceeded")

	// Новый экземпляр сервиса должен увидеть тот же счётчик попыток.
	f.users = service.New(postgres.Repository{Pool: f.pool}, f.mail, f.cfg)
	in.Code = actual
	_, err = f.users.Register(ctx, in)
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
	_, err = f.users.Register(ctx, in)
	assertCode(t, err, "consent_version_changed")
	in.Version = f.cfg.ConsentVersion
	start = make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			_, err := f.users.Register(ctx, in)
			done <- err
		}()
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

	// Ошибка базы после верной проверки кода откатывает его погашение.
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

	_, err = f.users.Register(ctx, in)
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
	state, err := f.users.Authenticate(ctx, session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if state.Pending || state.Profile.StudentID != nil || !state.Profile.StudentDomain {
		t.Fatal("unexpected initial profile")
	}

	faculties, err := f.users.Faculties(ctx)
	if err != nil || len(faculties) == 0 {
		t.Fatal("faculties", err)
	}

	groups, err := f.users.Groups(ctx, 0, 0)
	if err != nil || len(groups) < 2 {
		t.Fatal("requires demo groups", err)
	}

	enrolled, err := f.users.Enroll(ctx, state.Profile, groups[0].ID)
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.users.Enroll(ctx, state.Profile, groups[1].ID)
	assertCode(t, err, "student_exists")
	if err = f.admin.MoveStudent(ctx, f.adminID, admin.StudentTransfer{StudentID: enrolled.StudentID, GroupID: groups[1].ID, Reason: "Перевод по заявлению"}); err != nil {
		t.Fatal(err)
	}
	if err = f.admin.GrantRole(ctx, f.adminID, admin.RoleChange{UserID: enrolled.StudentID, Role: "shop"}); err != nil {
		t.Fatal(err)
	}

	if err = f.admin.GrantRole(ctx, enrolled.StudentID, admin.RoleChange{UserID: enrolled.StudentID, Role: "teacher"}); err == nil {
		t.Fatal("non-admin granted role")
	}
	if err := f.admin.GrantRole(ctx, f.adminID, admin.RoleChange{UserID: enrolled.StudentID, Role: "admin"}); !errors.Is(err, admin.ErrForbidden) {
		t.Fatalf("grant admin: %v", err)
	}

	state, err = f.users.Authenticate(ctx, session.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Profile.Roles) != 1 || state.Profile.Roles[0] != "shop" || *state.Profile.GroupID != fmt.Sprint(groups[1].ID) {
		t.Fatal("stale authorization or group", state.Profile)
	}

	if err = f.admin.RevokeRole(ctx, f.adminID, admin.RoleChange{UserID: enrolled.StudentID, Role: "shop"}); err != nil {
		t.Fatal(err)
	}

	state, err = f.users.Authenticate(ctx, session.Token)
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

	rows, err = f.admin.List(ctx, f.adminID, "audit", admin.Filter{Table: "users", Record: fmt.Sprint(enrolled.StudentID), Limit: 100})
	if err != nil || len(rows) == 0 {
		t.Fatal("audit", err)
	}

	for _, row := range rows {
		if strings.Contains(string(row), email) || strings.Contains(string(row), state.Profile.FullName) {
			t.Fatal("sensitive field in audit")
		}
	}

	if err = f.admin.Anonymize(ctx, f.adminID, admin.UserAction{UserID: enrolled.StudentID, Reason: "Обработка запроса"}); err == nil {
		t.Fatal("anonymized active user")
	}
	if err = f.admin.Deactivate(ctx, f.adminID, admin.UserAction{UserID: enrolled.StudentID, Reason: "Окончание обучения"}); err != nil {
		t.Fatal(err)
	}

	_, err = f.users.Authenticate(ctx, session.Token)
	assertCode(t, err, "session_expired")
	if err = f.admin.Anonymize(ctx, f.adminID, admin.UserAction{UserID: enrolled.StudentID, Reason: "Обработка запроса"}); err != nil {
		t.Fatal(err)
	}
	if err = f.admin.Anonymize(ctx, f.adminID, admin.UserAction{UserID: enrolled.StudentID, Reason: "Обработка запроса"}); err != nil {
		t.Fatal(err)
	}
}

type pauseLogin struct {
	service.Repository
	entered, proceed chan struct{}
}

func (p pauseLogin) Within(ctx context.Context, id int64, fn func(context.Context, service.Tx) error) error {
	// Приостанавливаем вход между проверкой старого хеша и блокировкой пользователя.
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

				session, err = f.users.Login(ctx, model.Credentials{Email: email, Password: pw}, "fixture")
				if err == nil && scenario == "onboarding" {
					_, sameErr := f.users.Onboard(ctx, id, session.Token, model.Onboarding{Password: pw, Consent: true, Version: f.cfg.ConsentVersion})
					assertCode(t, sameErr, "validation_failed")
				}

				if err != nil || !session.Onboarding {
					t.Fatal("temporary login", err)
				}

				_, err = f.users.RequestCode(ctx, "password_reset", model.CodeRequest{Email: email})
				if err != nil || f.mail.code(email, "password_reset") != "" {
					t.Fatal("pending teacher received reset code", err)
				}
			} else {
				_, session = f.registration(t, email, pw)
				state, err := f.users.Authenticate(ctx, session.Token)
				if err != nil {
					t.Fatal(err)
				}

				id = state.Profile.ID
			}

			gate := pauseLogin{Repository: postgres.Repository{Pool: f.pool}, entered: make(chan struct{}), proceed: make(chan struct{})}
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
				err = f.users.Reset(ctx, model.Reset{Email: email, Code: code, Password: newpw})
			case "deactivate":
				err = f.admin.Deactivate(ctx, f.adminID, admin.UserAction{UserID: id, Reason: "Закрытие доступа"})
			case "onboarding":
				_, err = f.users.Onboard(ctx, id, session.Token, model.Onboarding{Password: newpw, Consent: true, Version: f.cfg.ConsentVersion})
			case "reissue":
				var result admin.Provisioned
				result, err = f.admin.TemporaryPassword(ctx, f.adminID, admin.TeacherAction{TeacherID: teacherID, Reason: "Замена временного пароля"})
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

			_, err = f.users.Authenticate(ctx, session.Token)
			assertCode(t, err, "session_expired")
			if scenario != "deactivate" {
				s, err := f.users.Login(ctx, model.Credentials{Email: email, Password: newpw}, "fixture")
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
	_, err := f.users.RequestCode(ctx, "registration", model.CodeRequest{Email: email, Consent: true})
	assertCode(t, err, "mail_unavailable")
	f.mail.err = nil

	_, err = f.users.RequestCode(ctx, "registration", model.CodeRequest{Email: email, Consent: true})
	assertCode(t, err, "code_resend_too_soon")
	sent, err := f.users.RequestCode(ctx, "password_reset", model.CodeRequest{Email: f.email("unknown")})
	if err != nil || sent.NextRetry.Before(time.Now()) || f.mail.deliveries != 0 {
		t.Fatal("neutral response", err)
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
		_, err := f.users.Login(ctx, credential, "test ip")
		if i < 5 {
			assertCode(t, err, "invalid_credentials")
		} else {
			assertCode(t, err, "login_locked")
		}
	}

	credential.Password = password
	_, err := f.users.Login(ctx, credential, "test ip")
	assertCode(t, err, "login_locked")
	err = f.users.Reset(ctx, model.Reset{Email: email, Code: in.Code, Password: suffix()})
	assertCode(t, err, "code_invalid")

	if err = f.users.Logout(ctx, s.Token); err != nil {
		t.Fatal(err)
	}

	_, err = f.users.Authenticate(ctx, s.Token)
	assertCode(t, err, "session_expired")
	_, err = f.users.Authenticate(ctx, "not a session")
	assertCode(t, err, "unauthenticated")
}

func TestFT2DropExpiredSessions(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	expired := sha256.Sum256([]byte("expired-" + f.tag))
	active := sha256.Sum256([]byte("active-" + f.tag))
	const insert = `
        INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
        VALUES
            ($1, $3, now() - INTERVAL '2 hours', now() - INTERVAL '1 hour'),
            ($2, $3, now(), now() + INTERVAL '1 hour')
    `

	if _, err := f.pool.Exec(ctx, insert, expired[:], active[:], f.adminID); err != nil {
		t.Fatal(err)
	}

	repo := postgres.Repository{Pool: f.pool}
	for range 2 {
		if err := repo.DropExpiredSessions(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := repo.Session(ctx, expired[:]); !errors.Is(err, model.ErrMissing) {
		t.Fatalf("expected expired session to be deleted: %v", err)
	}

	session, err := repo.Session(ctx, active[:])
	if err != nil || session.Profile.ID != f.adminID {
		t.Fatalf("expected active session to be preserved: %v", err)
	}
}
