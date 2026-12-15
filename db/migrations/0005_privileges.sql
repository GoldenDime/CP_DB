-- +goose Up
-- Миграция 0005. Права ролей.
--
--   mai_app    — сервер на Go: читает всё, пишет только то, что нужно сервисам;
--   mai_admin  — личные логины технических операторов (назначение admin);
--   mai_report — только чтение представлений-метрик m_*.

SET search_path = mai, pg_catalog;

-- Сначала забираем права «по умолчанию» у всех.
REVOKE ALL ON ALL TABLES    IN SCHEMA mai FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA mai FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION audit_row(), ledger_apply(), refresh_attendance_by_group_month() FROM PUBLIC;

GRANT USAGE ON SCHEMA mai TO mai_app, mai_admin, mai_report;


-- =====================================================================
-- mai_app: сервер на Go
-- =====================================================================

GRANT SELECT ON ALL TABLES    IN SCHEMA mai TO mai_app;
REVOKE SELECT ON installation FROM mai_app;
GRANT USAGE  ON ALL SEQUENCES IN SCHEMA mai TO mai_app;

-- Справочники и учётные записи: добавлять и менять.
GRANT INSERT, UPDATE ON users, students, teachers, products, parameters, groups, faculties, subjects TO mai_app;
-- Роли: назначать и снимать.
GRANT INSERT, DELETE ON user_roles TO mai_app;
-- Сессии и коды входа: полный доступ.
GRANT INSERT, UPDATE, DELETE ON sessions, auth_codes TO mai_app;
-- История: только добавление.
GRANT INSERT ON balances, attendances, orders, order_events, ledger TO mai_app;

-- Для SELECT ... FOR UPDATE достаточно права UPDATE на один столбец заказа.
GRANT UPDATE (id) ON orders TO mai_app;
GRANT INSERT, UPDATE (starts_at, ends_at) ON time_slots TO mai_app;
GRANT EXECUTE ON FUNCTION refresh_attendance_by_group_month() TO mai_app;

-- В отметке можно менять только статус и время отметки.
GRANT UPDATE (status, marked_at) ON attendances TO mai_app;

-- В занятии можно менять только состояние ведомости.
GRANT UPDATE (attendance_submitted_at, attendance_version) ON lessons TO mai_app;
GRANT INSERT (lesson_date, kind, room, mai_code, teacher_id, subject_id, slot_no,
              attendance_submitted_at, attendance_version) ON lessons TO mai_app;
GRANT INSERT ON lesson_groups TO mai_app;

-- В операции db_user заполняет только БД.
GRANT INSERT (type, student_id, attendance_id, order_id, user_id, idempotency_key,
              original_operation_id, created_at) ON operations TO mai_app;

-- Сверка балансов исправляет проекцию под той же блокировкой, что и проведение.
GRANT UPDATE (value, updated_at, checked_at) ON balances TO mai_app;


-- =====================================================================
-- mai_admin: технический оператор
-- =====================================================================
-- Штатное администрирование идёт через HTTP API /api/v1/admin/*.
-- Оператору нужно только назначить роль admin (db/admin.sql).

GRANT SELECT ON users, roles, user_roles, audit_log TO mai_admin;
GRANT INSERT, DELETE ON user_roles TO mai_admin;


-- =====================================================================
-- mai_report: отчёты
-- =====================================================================

GRANT SELECT ON
    m_attendance_facts,
    m_groups,
    m_paid_order_dates,
    m_point_movements,
    m_sales_by_product,
    m_student_active_intervals,
    mv_attendance_by_group_month
TO mai_report;

GRANT EXECUTE ON FUNCTION
    attendance_rate(bigint, date, date),
    semester_report(date, date, integer, bigint, bigint)
TO mai_report, mai_app;

-- Новые функции владельца схемы по умолчанию никому не доступны.
ALTER DEFAULT PRIVILEGES FOR ROLE mai_owner IN SCHEMA mai REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
