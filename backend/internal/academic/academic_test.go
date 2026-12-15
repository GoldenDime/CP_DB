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
	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"github.com/goldendime/it_project/backend/internal/academic/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/academic/service"
	httptransport "github.com/goldendime/it_project/backend/internal/academic/transport/http"
	"github.com/goldendime/it_project/backend/internal/database"
	"github.com/goldendime/it_project/backend/internal/points/model"
	pointsPostgres "github.com/goldendime/it_project/backend/internal/points/repository/postgres"
	pointsService "github.com/goldendime/it_project/backend/internal/points/service"
	pointsHTTP "github.com/goldendime/it_project/backend/internal/points/transport/http"
	"github.com/goldendime/it_project/backend/internal/worker"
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

func tag() string {
	var raw [5]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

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
	return fixtureWithGroups(t, key, date, subject, conflict, 2)
}

func fixtureWithGroups(t *testing.T, key, date, subject string, conflict bool, count int) string {
	t.Helper()
	var groups []any
	for i := 1; i <= count; i++ {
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

func createUser(t *testing.T, pool *pgxpool.Pool) int64 {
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
	svc := service.Service{Repo: postgres.New(pool), Now: func() time.Time { return today }, Location: loc, Spring: "02-01", Autumn: "09-01"}

	mod := academic.New(pool)
	balances := pointsService.New(pointsPostgres.New(pool))
	path := fixture(t, suffix, today.Format(time.DateOnly), "Test lecture", false)
	imp, err := mod.Import(ctx, path)
	if err != nil || imp.Added != 1 {
		t.Fatalf("import %+v %v", imp, err)
	}

	imp, err = mod.Import(ctx, path)
	if err != nil || imp.Updated != 0 || imp.Preserved != 1 {
		t.Fatalf("repeat %+v %v", imp, err)
	}

	teacher, student := createUser(t, pool), createUser(t, pool)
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
		go func() { defer wg.Done(); _, err := svc.SubmitAttendance(ctx, id, teacher, batch); results <- err }()
	}

	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, a.ErrRevision) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}

	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}

	bal, err := balances.GetBalance(ctx, student)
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
	today = today.Add(time.Hour)
	exec(t, pool, editRate, "3")
	sheet, err = svc.SubmitAttendance(ctx, id, teacher, roster(1, "absent"))
	if err != nil || sheet.Version != 2 || !sheet.Submitted.Equal(stamp) {
		t.Fatalf("reversal %+v %v", sheet, err)
	}

	bal, err = balances.GetBalance(ctx, student)
	if err != nil || bal.Balance != 0 {
		t.Fatalf("expected full reversal, got %+v %v", bal, err)
	}

	sheet, err = svc.SubmitAttendance(ctx, id, teacher, roster(2, "present"))
	if err != nil || sheet.Version != 3 {
		t.Fatalf("re-award %+v %v", sheet, err)
	}

	history, err := balances.GetMovements(ctx, points.GetMovementsParams{StudentID: student, Kind: "attendance", Page: 1, Size: 50})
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

	n, err := balances.ReconcileBalances(ctx)
	if err != nil || n < 1 {
		t.Fatalf("reconcile %d %v", n, err)
	}

	bal, err = balances.GetBalance(ctx, student)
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

	if _, err = svc.SubmitAttendance(ctx, id, teacher, roster(3, "absent")); err == nil {
		t.Fatal("stale roster accepted")
	}

	empty := a.Batch{Version: &sheet.Version, Marks: []a.Mark{}}
	if sheet, err = svc.SubmitAttendance(ctx, id, teacher, empty); err != nil || len(sheet.Marks) != 0 || sheet.Version != 4 {
		t.Fatalf("empty %+v %v", sheet, err)
	}

	// Проверяем роль и строковое представление суммы в HTTP-ответе.
	router := chi.NewRouter()
	httptransport.New(&svc, loc).Register(router)
	pointsHTTP.New(balances).Register(router)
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

		firstPage, err := balances.GetMovements(ctx, points.GetMovementsParams{StudentID: student, Kind: "attendance", Page: 1, Size: 50})
		if err != nil || len(firstPage.Items) != 50 || firstPage.Total != 54 {
			t.Fatalf("first page size=%d total=%d error=%v", len(firstPage.Items), firstPage.Total, err)
		}

		secondPage, err := balances.GetMovements(ctx, points.GetMovementsParams{StudentID: student, Kind: "attendance", Page: 2, Size: 50})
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

	// В следующей выгрузке присутствует ещё одна существующая группа.
	// Сравниваем полный состав, чтобы поймать позднюю вставку без конфликта PK.
	const addGroup = `
		INSERT INTO groups (number, course, faculty_id)
		SELECT $1, course, faculty_id
		FROM groups
		WHERE number = $2
	`
	exec(t, pool, addGroup, key+"-3", key+"-1")

	expanded := fixtureWithGroups(t, key, when, "Original", false, 3)
	r, err = s.Import(t.Context(), expanded)
	if err != nil || r.Added != 0 || r.Groups != 3 || r.Preserved != 1 || r.Conflicts != 1 {
		t.Fatalf("group change: %+v %v", r, err)
	}

	const originalGroups = `
		SELECT array_agg(g.number::text ORDER BY g.number) = ARRAY[$2::text, $3::text]
		FROM lessons l
		JOIN teachers t ON t.id = l.teacher_id
		JOIN lesson_groups lg ON lg.lesson_id = l.id
		JOIN groups g ON g.id = lg.group_id
		WHERE t.mai_code = $1
	`
	if !scalar[bool](t, pool, originalGroups, key, key+"-1", key+"-2") {
		t.Fatal("import changed historical groups")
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
	svc := service.Service{Repo: postgres.New(pool), Now: func() time.Time { return clock }, Location: loc, Spring: "02-01", Autumn: "09-01"}
	mod := academic.New(pool)
	balances := pointsService.New(pointsPostgres.New(pool))

	if _, err := mod.Import(ctx, fixture(t, suffix, d.Format(time.DateOnly), "Extra", false)); err != nil {
		t.Fatal(err)
	}

	teacher, student, admin := createUser(t, pool), createUser(t, pool), createUser(t, pool)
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
	httptransport.New(&svc, loc).Register(router)
	pointsHTTP.New(balances).Register(router)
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

	// За наносекунду до полуночи преподаватель ещё может внести исправления.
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

	// После сдачи только у добавленных студентов должна быть пометка «новый».
	newStudent := createUser(t, pool)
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
	if err != nil || sheet.Submitted == nil || !sheet.Submitted.Equal(first) || len(sheet.Marks) != 2 || !sheet.Marks[1].IsNew || sheet.Marks[1].StudentID != newStudent {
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

	// Повтор со старой ревизией отклоняется до проведения баллов.
	request("POST", adminPath, admin, "admin", string(body), 409)
	const findMark = `
		SELECT id
		FROM attendances
		WHERE lesson_id = $1 AND student_id = $2 AND group_id = $3
	`
	markID := scalar[int64](t, pool, findMark, id, student, group)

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

	// Администратор исправил статус после перевода. Проверяем саму запись,
	// время первой сдачи и обе операции, включая ссылку на исходное начисление.
	const corrected = `
		SELECT a.status = 'absent'
		    AND l.attendance_submitted_at = $5
		    AND l.attendance_version = 4
		    AND (SELECT COUNT(*) FROM operations WHERE attendance_id = a.id) = 2
		    AND (SELECT COUNT(*) FROM ledger WHERE student_id = $3) = 2
		    AND EXISTS (
		        SELECT 1
		        FROM operations o
		        JOIN operations c ON c.original_operation_id = o.id
		        JOIN ledger credit ON credit.operation_id = o.id
		        JOIN ledger debit ON debit.operation_id = c.id
		        WHERE o.attendance_id = a.id AND c.attendance_id = a.id
		            AND credit.amount = 10 AND debit.amount = -10
		    )
		FROM attendances a
		JOIN lessons l ON l.id = a.lesson_id
		WHERE a.id = $1 AND a.lesson_id = $2 AND a.student_id = $3 AND a.group_id = $4
	`
	if !scalar[bool](t, pool, corrected, markID, id, student, group, first) {
		t.Fatal("correction changed history or duplicated a movement")
	}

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
	file := fixture(t, key, time.Now().In(loc).Format(time.DateOnly), "Worker test", false)
	module := academic.New(pool)
	run := func(ctx context.Context) error {
		return worker.Run(ctx, pool, worker.Schedule{ImportAt: "03:00", ReconcileEvery: time.Hour}, worker.Tasks{
			Import: func(ctx context.Context) error { _, err := module.Import(ctx, file); return err },
		})
	}
	workerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	finished := make(chan error, 1)
	go func() { finished <- run(workerCtx) }()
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

	if err := run(ctx); !errors.Is(err, worker.ErrBusy) {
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

// Ошибка триггера на последнем движении должна откатить и первое начисление,
// включая аудит. После исправления причины можно повторить исходный запрос.
func TestBP7_BP8_BP9_BP21_RollbackAndReplay(t *testing.T) {
	pool := poolForTest(t)
	ctx := t.Context()
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}

	d := time.Now().In(loc)
	now := time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, loc)
	svc := service.Service{Repo: postgres.New(pool), Now: func() time.Time { return now }, Location: loc}
	key := tag()
	path := fixture(t, key, d.Format(time.DateOnly), "Rollback", false)

	if _, err := academic.New(pool).Import(ctx, path); err != nil {
		t.Fatal(err)
	}

	teacher, first, last := createUser(t, pool), createUser(t, pool), createUser(t, pool)
	const linkTeacher = `
		UPDATE teachers
		SET user_id = $1
		WHERE mai_code = $2
	`
	exec(t, pool, linkTeacher, teacher, key)

	lessons, err := svc.Lessons(ctx, teacher, now)
	if err != nil || len(lessons) != 1 {
		t.Fatalf("lessons %+v %v", lessons, err)
	}

	id := lessons[0].ID
	const groupQuery = `
		SELECT id FROM groups WHERE number = $1
	`
	group := scalar[int](t, pool, groupQuery, key+"-1")
	const enroll = `
		INSERT INTO students (id,group_id) VALUES ($1,$3), ($2,$3)
	`
	exec(t, pool, enroll, first, last, group)

	// Переполнение bigint произойдёт при применении последнего движения.
	const balances = `
		INSERT INTO balances (student_id, value)
		VALUES ($1, 0), ($2, 9223372036854775807)
	`
	exec(t, pool, balances, first, last)
	batch := a.Batch{Version: new(int64), Marks: []a.Mark{
		{StudentID: last, GroupID: group, Key: uuid.NewString(), Status: a.Present},
		{StudentID: first, GroupID: group, Key: uuid.NewString(), Status: a.Present},
	}}
	_, err = svc.SubmitAttendance(ctx, id, teacher, batch)
	if database.SQLState(err) != "22003" {
		t.Fatalf("expected overflow, got %v", err)
	}

	const rolledBack = `
		SELECT attendance_version = 0 AND attendance_submitted_at IS NULL
		    AND NOT EXISTS (SELECT 1 FROM attendances WHERE lesson_id = $1)
		    AND NOT EXISTS (SELECT 1 FROM operations WHERE user_id = $2)
		    AND NOT EXISTS (SELECT 1 FROM ledger WHERE student_id IN ($3, $4))
		    AND NOT EXISTS (SELECT 1 FROM audit_log WHERE user_id = $2)
		    AND (SELECT value FROM balances WHERE student_id = $3) = 0
		FROM lessons WHERE id = $1
	`
	if !scalar[bool](t, pool, rolledBack, id, teacher, first, last) {
		t.Fatal("partial sheet committed")
	}

	const reset = `
		UPDATE balances SET value = 0 WHERE student_id = $1
	`
	exec(t, pool, reset, last)
	stamp := now
	for version := int64(0); version <= 2; version++ {
		batch.Version = &version
		if version == 2 {
			for i := range batch.Marks {
				batch.Marks[i].Key = uuid.NewString()
			}
		}

		sheet, err := svc.SubmitAttendance(ctx, id, teacher, batch)
		if err != nil || sheet.Version != version+1 || sheet.Submitted == nil || !sheet.Submitted.Equal(stamp) {
			t.Fatalf("submission %d: %+v %v", version, sheet, err)
		}

		now = now.Add(time.Hour)
	}

	const once = `
		SELECT COUNT(*) = 2
		    AND COUNT(DISTINCT a.student_id) = 2
		    AND COUNT(DISTINCT o.id) = 2
		    AND BOOL_AND(b.value = le.amount AND le.amount > 0)
		FROM attendances a
		JOIN operations o ON o.attendance_id = a.id
		JOIN ledger le ON le.operation_id = o.id
		JOIN balances b ON b.student_id = a.student_id
		WHERE a.lesson_id = $1
	`
	if !scalar[bool](t, pool, once, id) {
		t.Fatal("duplicate operation or movement")
	}
}
