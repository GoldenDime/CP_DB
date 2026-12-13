-- +goose Up
-- Миграция 0004. Права ролей.
--
--   mai_app    — сервер на Go: читает всё, пишет только то, что нужно сервисам;
--   mai_admin  — личные логины технических операторов (назначение admin);
--   mai_report — только чтение представлений-метрик m_*.
-- Неизменяемую историю дополнительно защищают триггеры из миграции 0002.

SET search_path = mai, pg_catalog;

-- Сначала забираем права «по умолчанию» у всех.
REVOKE ALL ON ALL TABLES    IN SCHEMA mai FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA mai FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA mai FROM PUBLIC;

GRANT USAGE ON SCHEMA mai TO mai_app, mai_admin, mai_report;


-- =====================================================================
-- mai_app: сервер на Go
-- =====================================================================

GRANT SELECT ON ALL TABLES    IN SCHEMA mai TO mai_app;
GRANT USAGE  ON ALL SEQUENCES IN SCHEMA mai TO mai_app;

-- Справочники и учётные записи: добавлять и менять.
GRANT INSERT, UPDATE ON users, students, teachers, products, parameters, groups, faculties, subjects TO mai_app;
-- Роли: назначать и снимать.
GRANT INSERT, DELETE ON user_roles TO mai_app;
-- Сессии и коды входа: полный доступ.
GRANT INSERT, UPDATE, DELETE ON sessions, auth_codes TO mai_app;
-- История: только добавление.
GRANT INSERT ON balances, attendances, orders, order_events, ledger TO mai_app;

-- В отметке можно менять только статус и время отметки.
GRANT UPDATE (status, marked_at) ON attendances TO mai_app;

-- В занятии можно менять только состояние ведомости.
GRANT UPDATE (attendance_submitted_at, attendance_version) ON lessons TO mai_app;
-- При создании занятия creation_xid не передаётся: его ставит БД.
GRANT INSERT (lesson_date, kind, room, mai_code, teacher_id, subject_id, slot_no,
              attendance_submitted_at, attendance_version) ON lessons TO mai_app;
GRANT INSERT ON lesson_groups TO mai_app;

-- В операции db_user и creation_xid тоже заполняет только БД.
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
    m_attendance_by_group_month,
    m_chronic_absentees,
    m_attendance_by_slot,
    m_parameter_changes,
    m_marking_quality,
    m_points_flow,
    m_purchasers,
    m_pickup_time,
    m_sales_by_product,
    m_assortment,
    m_balance_mismatches,
    m_marking_discipline,
    m_active_teachers,
    m_access_fixes
TO mai_report;

-- Новые функции владельца схемы по умолчанию никому не доступны.
ALTER DEFAULT PRIVILEGES FOR ROLE mai_owner IN SCHEMA mai REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
