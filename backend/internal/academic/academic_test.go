package academic_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/goldendime/it_project/backend/internal/academic"
	a "github.com/goldendime/it_project/backend/internal/academic/pkg"
	"github.com/goldendime/it_project/backend/internal/academic/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	httptransport "github.com/goldendime/it_project/backend/internal/academic/transport/http"
	"github.com/goldendime/it_project/backend/pkg/web"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func poolForTest(t *testing.T) *pgxpool.Pool {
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
func tag() string { var raw [5]byte; _, _ = rand.Read(raw[:]); return hex.EncodeToString(raw[:]) }
func scalar[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	var n T
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, key, date, subject string, conflict bool) string {
	t.Helper()
	var groups []any
	for i := 1; i <= 2; i++ {
		name := fmt.Sprintf("%s-%d", key, i)
		title := subject
		if i == 2 && conflict {
			title += " alt"
		}
		row := map[string]any{"time_start": "09:00:00", "time_end": "10:30:00", "lector": map[string]string{key: "Sample Teacher"}, "room": map[string]string{"R": "101"}, "type": map[string]int{"ЛК": 1}}
		day := map[string]any{"pairs": map[string]any{"09:00:00": map[string]any{title: row}}}
		groups = append(groups, map[string]any{"name": name, "fac": "Test " + key, "course": "1", "schedule": map[string]any{"group": name, date: day}})
	}
	data, err := json.Marshal(map[string]any{"source": "test", "groups": groups})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "schedule.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func account(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	const query = `
		INSERT INTO users(email, full_name, password_hash, consent_at, consent_version)
		    VALUES ($1, 'Sample Person', 'fixture', now(), 'v1')
		RETURNING id
	`
	return scalar[int64](t, pool, query, tag()+"@student.mai.demo")
}

func TestBP7_BP8_BP9_BP22_AttendanceAndReconciliation(t *testing.T) {
	pool := poolForTest(t)
	ctx := t.Context()
	suffix := tag()
	loc, _ := time.LoadLocation("Europe/Moscow")
	d := time.Now().In(loc)
	today := time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, loc)
	svc := service.Service{Repo: &postgres.Repository{Pool: pool}, Now: func() time.Time { return today }, Location: loc, Spring: "02-01", Autumn: "09-01"}
	mod := academic.New(pool)
	path := fixture(t, suffix, today.Format(time.DateOnly), "Test lecture", false)
	imp, err := mod.Import(ctx, path)
	if err != nil || imp.Added != 1 {
		t.Fatalf("import %+v %v", imp, err)
	}
	imp, err = mod.Import(ctx, path)
	if err != nil || imp.Updated != 0 || imp.Preserved != 1 {
		t.Fatalf("repeat %+v %v", imp, err)
	}
	teacher, student := account(t, pool), account(t, pool)
	const query = `
		UPDATE teachers
		SET
		    user_id = $1
		WHERE mai_code = $2
	`
	exec(t, pool, query, teacher, suffix)
	const selectGroupsQuery = `
		SELECT id
		FROM groups
		WHERE number = $1
	`
	first := scalar[int](t, pool, selectGroupsQuery, suffix+"-1")
	second := scalar[int](t, pool, selectGroupsQuery, suffix+"-2")
	const insertStudentsQuery = `
		INSERT INTO students(id, group_id)
		    VALUES ($1, $2)
	`
	exec(t, pool, insertStudentsQuery, student, first)
	const insertBalancesQuery = `
		INSERT INTO balances(student_id)
		    VALUES ($1)
	`
	exec(t, pool, insertBalancesQuery, student)
	lessons, err := svc.Lessons(ctx, teacher, today)
	if err != nil || len(lessons) != 1 || len(lessons[0].Groups) != 2 {
		t.Fatalf("lessons %+v %v", lessons, err)
	}
	id := lessons[0].ID
	if _, err := svc.Sheet(ctx, id, student, false); err == nil {
		t.Fatal("unauthorized teacher read sheet")
	}
	sheet, err := svc.Sheet(ctx, id, teacher, false)
	if err != nil || len(sheet.Marks) != 1 || sheet.Marks[0].IsNew || sheet.Marks[0].Status != nil {
		t.Fatalf("sheet %+v %v", sheet, err)
	}
	roster := func(version int64, status string) a.Batch {
		return a.Batch{Version: &version, Marks: []a.Mark{{StudentID: student, GroupID: first, Status: status, Key: uuid.NewString()}}}
	}
	const editRate = `
		UPDATE parameters
		SET
		    value = $1
		WHERE code = 'points_per_lesson'
	`
	const selectParametersQuery = `
		SELECT value
		FROM parameters
		WHERE code = 'points_per_lesson'
	`
	prevRate := scalar[string](t, pool, selectParametersQuery)
	defer exec(t, pool, editRate, prevRate)
	exec(t, pool, editRate, "10")
	batch := roster(0, "present")
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := svc.Save(ctx, id, teacher, batch, nil); results <- err }()
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		var problem a.Problem
		if err == nil {
			success++
		} else if errors.As(err, &problem) && problem.Code == "attendance_revision_conflict" {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	bal, err := svc.Balance(ctx, student)
	if err != nil || bal.Balance != 10 {
		t.Fatalf("balance %+v %v", bal, err)
	}
	const updateStudentsQuery = `
		UPDATE students
		SET
		    group_id = $1
		WHERE id = $2
	`
	exec(t, pool, updateStudentsQuery, second, student)
	sheet, err = svc.Sheet(ctx, id, teacher, false)
	if err != nil || sheet.Marks[0].GroupID != first || sheet.Marks[0].ReadOnly {
		t.Fatalf("group transfer %+v %v", sheet, err)
	}
	stamp := *sheet.Submitted
	sheet, err = svc.Save(ctx, id, teacher, roster(1, "absent"), nil)
	if err != nil || sheet.Version != 2 || !sheet.Submitted.Equal(stamp) {
		t.Fatalf("reversal %+v %v", sheet, err)
	}
	exec(t, pool, editRate, "3")
	sheet, err = svc.Save(ctx, id, teacher, roster(2, "present"), nil)
	if err != nil || sheet.Version != 3 {
		t.Fatalf("re-award %+v %v", sheet, err)
	}
	history, err := svc.Movements(ctx, student, time.Time{}, time.Time{}, "attendance", 1, 50)
	if err != nil || history.Total != 3 || history.Items[1].Original == nil || history.Items[2].Compensation == nil {
		t.Fatalf("history %+v %v", history, err)
	}
	att, err := svc.Attendance(ctx, student, time.Time{}, time.Time{})
	if err != nil || att.Total != 1 || *att.Percent != 100 || att.Items[0].Points != 3 {
		t.Fatalf("stats %+v %v", att, err)
	}
	const updateBalancesQuery = `
		UPDATE balances
		SET
		    value = -100
		WHERE student_id = $1
	`
	exec(t, pool, updateBalancesQuery, student)
	n, err := mod.Reconcile(ctx)
	if err != nil || n < 1 {
		t.Fatalf("reconcile %d %v", n, err)
	}
	bal, err = svc.Balance(ctx, student)
	if err != nil || bal.Balance != 3 || bal.Checked == nil {
		t.Fatalf("reconciliation %+v %v", bal, err)
	}
	const updateUsersQuery = `
		UPDATE users
		SET
		    is_active = FALSE
		WHERE id = $1
	`
	exec(t, pool, updateUsersQuery, student)
	if _, err = svc.Save(ctx, id, teacher, roster(3, "absent"), nil); err == nil {
		t.Fatal("stale roster accepted")
	}
	empty := a.Batch{Version: &sheet.Version, Marks: []a.Mark{}}
	if sheet, err = svc.Save(ctx, id, teacher, empty, nil); err != nil || len(sheet.Marks) != 0 || sheet.Version != 4 {
		t.Fatalf("empty %+v %v", sheet, err)
	}
	// HTTP path decodes decimal strings and applies actual role middleware.
	router := chi.NewRouter()
	httptransport.Handler{Service: &svc}.Register(router)
	req := web.WithUser(httptest.NewRequest(http.MethodGet, "/student/balance", nil), student, nil, true)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"balance":"3"`) {
		t.Fatalf("HTTP %d %s", rec.Code, rec.Body.String())
	}
	t.Run("FT7_history_page_tie", func(t *testing.T) {
		const createHistory = `
			WITH created AS (
				INSERT INTO lessons (lesson_date, kind, subject_id, teacher_id, slot_no, attendance_submitted_at, attendance_version)
				SELECT l.lesson_date - d, l.kind, l.subject_id, l.teacher_id, l.slot_no, now(), 1
				FROM lessons l CROSS JOIN generate_series(1, 51) d
				WHERE l.id = $1
				RETURNING id
			), grouped AS (
				INSERT INTO lesson_groups (lesson_id, group_id)
				SELECT id, $2 FROM created
				RETURNING lesson_id, group_id
			), marked AS (
				INSERT INTO attendances (lesson_id, group_id, student_id, status)
				SELECT lesson_id, group_id, $3, 'present' FROM grouped
				RETURNING id
			), awarded AS (
				INSERT INTO operations (type, attendance_id, student_id, user_id, idempotency_key, created_at)
				SELECT 'attendance_award', id, $3, $4, gen_random_uuid(), now() FROM marked
				RETURNING id, student_id
			)
			INSERT INTO ledger (operation_id, student_id, amount)
			SELECT id, student_id, 1 FROM awarded
		`
		exec(t, pool, createHistory, id, first, student, teacher)
		firstPage, err := svc.Movements(ctx, student, time.Time{}, time.Time{}, "attendance", 1, 50)
		if err != nil || len(firstPage.Items) != 50 || firstPage.Total != 54 {
			t.Fatalf("first page size=%d total=%d error=%v", len(firstPage.Items), firstPage.Total, err)
		}
		secondPage, err := svc.Movements(ctx, student, time.Time{}, time.Time{}, "attendance", 2, 50)
		if err != nil || len(secondPage.Items) != 4 {
			t.Fatalf("second page size=%d error=%v", len(secondPage.Items), err)
		}
		items := append(firstPage.Items, secondPage.Items...)
		for i := 1; i < 51; i++ {
			if !items[i].Created.Equal(items[0].Created) || items[i].ID >= items[i-1].ID {
				t.Fatalf("unstable history order at index %d", i)
			}
		}
	})

}

func TestFT11_ConflictAndAdvisoryLease(t *testing.T) {
	pool := poolForTest(t)
	s := academic.New(pool)
	key := tag()
	loc, _ := time.LoadLocation("Europe/Moscow")
	when := time.Now().In(loc).Format(time.DateOnly)
	bad := fixture(t, key, when, "Original", true)
	r, err := s.Import(t.Context(), bad)
	if err != nil || r.Conflicts != 1 || r.Added != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	good := fixture(t, key, when, "Original", false)
	r, err = s.Import(t.Context(), good)
	if err != nil || r.Added != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	other := fixture(t, key, when, "Different", false)
	r, err = s.Import(t.Context(), other)
	if err != nil || r.Preserved != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	const query = `
		SELECT
		    count(*)
		FROM lessons l
		    JOIN teachers t ON l.teacher_id = t.id
		    JOIN subjects s ON l.subject_id = s.id
		WHERE t.mai_code = $1
		    AND s.name = 'Original'
	`
	count := scalar[int](t, pool, query, key)
	if count != 1 {
		t.Fatalf("historical lesson changed")
	}
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	session := conn.Hijack()
	defer func() {
		if err := session.Close(context.Background()); err != nil {
			t.Errorf("close import lock session: %v", err)
		}
	}()
	const selectLockQuery = `
		SELECT
		    pg_advisory_lock(hashtext('mai.import'))
	`
	if _, err = session.Exec(t.Context(), selectLockQuery); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Import(t.Context(), good); !errors.Is(err, a.ErrBusy) {
		t.Fatalf("concurrent import %v", err)
	}
}

func TestFT13_FT15_AdminTimeAndHistoricalGroup(t *testing.T) {
	pool := poolForTest(t)
	ctx := t.Context()
	suffix := tag()
	loc, _ := time.LoadLocation("Europe/Moscow")
	now := time.Now().In(loc)
	d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	first := d.Add(9 * time.Hour)
	clock := first.Add(-time.Nanosecond)
	svc := service.Service{Repo: &postgres.Repository{Pool: pool}, Now: func() time.Time { return clock }, Location: loc, Spring: "02-01", Autumn: "09-01"}
	mod := academic.New(pool)
	if _, err := mod.Import(ctx, fixture(t, suffix, d.Format(time.DateOnly), "Extra", false)); err != nil {
		t.Fatal(err)
	}
	teacher, student, admin := account(t, pool), account(t, pool), account(t, pool)
	const query = `
		UPDATE teachers
		SET
		    user_id = $1
		WHERE mai_code = $2
	`
	exec(t, pool, query, teacher, suffix)
	const selectGroupsQuery = `
		SELECT id
		FROM groups
		WHERE number = $1
	`
	group := scalar[int](t, pool, selectGroupsQuery, suffix+"-1")
	for _, id := range []int64{student, teacher} {
		const query = `
			INSERT INTO students(id, group_id)
			    VALUES ($1, $2)
		`
		exec(t, pool, query, id, group)
		const insertBalancesQuery = `
			INSERT INTO balances(student_id)
			    VALUES ($1)
		`
		exec(t, pool, insertBalancesQuery, id)
	}
	const selectLessonsQuery = `
		SELECT l.id
		FROM lessons l
		    JOIN teachers t ON l.teacher_id = t.id
		WHERE t.mai_code = $1
	`
	id := scalar[int64](t, pool, selectLessonsQuery, suffix)
	router := chi.NewRouter()
	httptransport.Handler{Service: &svc}.Register(router)
	request := func(method, path string, actor int64, role string, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if role != "" {
			req = web.WithUser(req, actor, []string{role}, true)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	target := fmt.Sprintf("/teacher/lessons/%d/attendance", id)
	adminPath := fmt.Sprintf("/admin/lessons/%d/attendance-corrections", id)
	mark := a.Mark{StudentID: student, GroupID: group, Key: uuid.NewString(), Status: "absent"}
	b := a.Batch{Version: new(int64), Marks: []a.Mark{mark}}
	body, _ := json.Marshal(b)
	beforeStart := request("PUT", target, teacher, "teacher", string(body), 409)
	if !strings.Contains(string(beforeStart), `"code":"attendance_not_open"`) {
		t.Fatalf("unexpected pre-start rejection: %s", beforeStart)
	}
	request("GET", target, student, "", "", 401)
	request("GET", target, student, "student", "", 403)
	clock = first
	request("PUT", target, teacher, "teacher", string(body), 200)
	// The teacher can still correct the sheet one nanosecond before the next day.
	clock = d.AddDate(0, 0, 1).Add(-time.Nanosecond)
	current, err := svc.Sheet(ctx, id, teacher, false)
	if err != nil {
		t.Fatal(err)
	}
	b.Version = &current.Version
	body, _ = json.Marshal(b)
	response := request("PUT", target, teacher, "teacher", string(body), 200)
	if !strings.Contains(string(response), `"attendance_version":"2"`) {
		t.Fatalf("same-day correction did not advance attendance revision: %s", response)
	}
	// Only newly enrolled students get the new badge after the first submission.
	newStudent := account(t, pool)
	const insertStudentsQuery = `
		INSERT INTO students(id, group_id)
		    VALUES ($1, $2)
	`
	exec(t, pool, insertStudentsQuery, newStudent, group)
	const insertBalancesQuery = `
		INSERT INTO balances(student_id)
		    VALUES ($1)
	`
	exec(t, pool, insertBalancesQuery, newStudent)
	sheet, err := svc.Sheet(ctx, id, teacher, false)
	if err != nil || len(sheet.Marks) != 2 || !sheet.Marks[1].IsNew || sheet.Marks[1].StudentID != newStudent {
		t.Fatalf("new student %+v %v", sheet, err)
	}
	clock = d.AddDate(0, 0, 1)
	b.Version = &sheet.Version
	body, _ = json.Marshal(b)
	afterMidnight := request("PUT", target, teacher, "teacher", string(body), 409)
	if !strings.Contains(string(afterMidnight), `"code":"attendance_locked"`) {
		t.Fatalf("unexpected after-midnight rejection: %s", afterMidnight)
	}
	bad := a.Correction{Mark: mark, Version: b.Version, Reason: "review"}
	bad.Key = uuid.NewString()
	bad.Status = "present"
	body, _ = json.Marshal(bad)
	request("POST", adminPath, admin, "admin", string(body), 422)
	amount := int64(10)
	bad.Amount = &amount
	body, _ = json.Marshal(bad)
	request("POST", adminPath, student, "admin", string(body), 409)
	request("POST", adminPath, admin, "admin", string(body), 200)
	var linked string
	const audit = `
		SELECT
		    new_value ->> '_reason'
		FROM audit_log
		WHERE table_name = 'attendances'
		    AND user_id = $1
		ORDER BY id DESC
		LIMIT 1
	`
	linked = scalar[string](t, pool, audit, admin)
	if linked != "review" {
		t.Fatal(linked)
	}
	const insertFacultiesQuery = `
		INSERT INTO faculties(name)
		    VALUES ($1)
		RETURNING id
	`
	fac := scalar[int](t, pool, insertFacultiesQuery, "Other "+suffix)
	const insertGroupsQuery = `
		INSERT INTO groups (number, course, faculty_id)
		    VALUES ($1, 1, $2)
		RETURNING id
	`
	away := scalar[int](t, pool, insertGroupsQuery, "other-"+suffix, fac)
	const updateStudentsQuery = `
		UPDATE students
		SET
		    group_id = $1
		WHERE id = $2
	`
	exec(t, pool, updateStudentsQuery, away, student)
	sheet, err = svc.Sheet(ctx, id, teacher, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range sheet.Marks {
		if m.StudentID == student && (!m.ReadOnly || m.GroupID != group) {
			t.Fatalf("historical row %+v", m)
		}
	}
	bad.Version = &sheet.Version
	bad.Status = "absent"
	bad.Key = uuid.NewString()
	bad.Amount = nil
	body, _ = json.Marshal(bad)
	request("POST", adminPath, admin, "admin", string(body), 200)
	request("GET", "/teacher/lessons?date=invalid", teacher, "teacher", "", 422)
	request("GET", "/teacher/lessons?date="+d.Format(time.DateOnly), teacher, "teacher", "", 200)
	request("GET", "/student/movements?kind=bogus", student, "student", "", 422)
	request("GET", "/student/movements?page=bad", student, "student", "", 422)
	request("GET", "/student/movements?page_size=10", student, "student", "", 200)
	request("GET", "/student/attendance?from="+d.Format(time.DateOnly)+"&to="+d.Format(time.DateOnly), student, "student", "", 200)
	request("GET", "/student/attendance?from=2026-03-01&to=2026-02-28", student, "student", "", 422)
	request("POST", adminPath, admin, "admin", "{", 400)
}
func TestFT11_WorkerLeaseAndCatchup(t *testing.T) {
	pool := poolForTest(t)
	ctx := t.Context()
	key := tag()
	loc, _ := time.LoadLocation("Europe/Moscow")
	t.Setenv("BS_IMPORT_FILE", fixture(t, key, time.Now().In(loc).Format(time.DateOnly), "Worker test", false))
	module := academic.New(pool)
	workerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- module.Worker(workerCtx) }()
	deadline := time.Now().Add(5 * time.Second)
	const query = `
		SELECT
		    EXISTS (
		        SELECT
		        FROM teachers
		        WHERE mai_code = $1)
	`
	for scalar[bool](t, pool, query, key) == false {
		if time.Now().After(deadline) {
			t.Fatal("catch-up did not import the current file")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := module.Worker(ctx); !errors.Is(err, a.ErrBusy) {
		t.Fatalf("second scheduler: %v", err)
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker shutdown timed out")
	}
}
