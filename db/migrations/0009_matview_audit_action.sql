-- +goose Up
-- Миграция 0009. Упрощение представлений, материализованная сводка
-- посещаемости и явный тип операции в журнале аудита.
--
-- 1) Удаляются представления, которые не использует ни сервер, ни отчёты,
--    ни тесты. Таблицы и данные не меняются.
-- 2) mv_attendance_by_group_month — материализованное представление
--    «посещаемость группы по месяцам» вместо обычного представления
--    m_attendance_by_group_month. Обновляет его функция
--    refresh_attendance_by_group_month(): её вызывает worker после
--    почасовой сверки балансов и администратор через API.
-- 3) В audit_log добавляется столбец action (INSERT / UPDATE / DELETE).
--    Старые записи заполняются по old_value и new_value, новые пишет
--    триггерная функция audit_row() из TG_OP.

SET search_path = mai, pg_catalog;


-- =====================================================================
-- 1. Лишние представления
-- =====================================================================
-- Метрики из миграции 0003, которые никто не читает. Остаются:
--   v_point_history, v_orders, v_unlinked_teacher_accounts — для сервера;
--   m_attendance_facts, m_groups, m_point_movements, m_sales_by_product,
--   m_student_active_intervals, m_paid_order_dates — для отчётов.

DROP VIEW m_chronic_absentees;
DROP VIEW m_attendance_by_slot;
DROP VIEW m_marking_quality;
DROP VIEW m_parameter_changes;
DROP VIEW m_points_flow;
DROP VIEW m_purchasers;
DROP VIEW m_pickup_time;
DROP VIEW m_assortment;
DROP VIEW m_balance_mismatches;
DROP VIEW m_marking_discipline;
DROP VIEW m_active_teachers;
DROP VIEW m_access_fixes;
DROP VIEW v_movements;
DROP VIEW v_lessons;
DROP VIEW v_student_attendance;
-- Заменяется материализованным представлением ниже.
DROP VIEW m_attendance_by_group_month;


-- =====================================================================
-- 2. Материализованное представление посещаемости по месяцам
-- =====================================================================
-- Отчёт читают часто (деканат, панель администратора), а данные за
-- прошедшие месяцы почти не меняются. Поэтому результат агрегации
-- хранится как таблица и пересчитывается по расписанию, а не при каждом
-- запросе. Цена — данные отстают от ledger до следующего обновления;
-- момент последнего пересчёта показывает столбец refreshed_at.
--
-- Процент посещаемости = present / (present + absent), как в API.
-- Группа берётся из отметки, то есть историческая.

CREATE MATERIALIZED VIEW mv_attendance_by_group_month AS
SELECT g.id AS group_id,
       g.number AS group_number,
       g.course,
       date_trunc('month', le.lesson_date)::date AS month,
       count(*) AS marks,
       count(*) FILTER (WHERE a.status = 'present') AS present,
       count(*) FILTER (WHERE a.status = 'absent') AS absent,
       round(100.0 * count(*) FILTER (WHERE a.status = 'present') / count(*), 1) AS rate_pct,
       now() AS refreshed_at                        -- время последнего пересчёта
FROM attendances a
JOIN lessons le ON le.id = a.lesson_id
JOIN groups g ON g.id = a.group_id
GROUP BY g.id, g.number, g.course, date_trunc('month', le.lesson_date)
WITH DATA;

-- Уникальный индекс нужен для REFRESH ... CONCURRENTLY: без него
-- PostgreSQL не может сопоставить старые и новые строки.
CREATE UNIQUE INDEX mv_attendance_by_group_month_key
    ON mv_attendance_by_group_month (group_id, month);
-- Фильтр отчёта по периоду.
CREATE INDEX mv_attendance_by_group_month_month_idx
    ON mv_attendance_by_group_month (month);

-- Обновить может только владелец материализованного представления,
-- поэтому функция работает с правами владельца (SECURITY DEFINER),
-- а приложению выдаётся только право её вызвать.
-- CONCURRENTLY: читатели во время пересчёта видят старые данные
-- и не ждут блокировку. Два одновременных пересчёта выполняются
-- по очереди.

-- +goose StatementBegin
CREATE FUNCTION refresh_attendance_by_group_month() RETURNS timestamptz
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = mai, pg_temp AS $$
BEGIN
    REFRESH MATERIALIZED VIEW CONCURRENTLY mv_attendance_by_group_month;
    RETURN now();
END $$;
-- +goose StatementEnd

GRANT SELECT ON mv_attendance_by_group_month TO mai_app, mai_report;
-- Функция с правами владельца: по умолчанию её может вызвать любой (PUBLIC),
-- поэтому право забирается явно и выдаётся только серверу.
REVOKE EXECUTE ON FUNCTION refresh_attendance_by_group_month() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION refresh_attendance_by_group_month() TO mai_app;


-- =====================================================================
-- 3. Тип операции в журнале аудита
-- =====================================================================
-- Журнал защищён от UPDATE триггером immutable. Чтобы заполнить новый
-- столбец у существующих строк, миграция на время своей транзакции
-- отключает этот триггер и сразу включает обратно. Отключить триггер
-- может только владелец таблицы, приложение этого сделать не может.

ALTER TABLE audit_log ADD COLUMN action varchar(6);

ALTER TABLE audit_log DISABLE TRIGGER immutable;

UPDATE audit_log
SET action = CASE
                 WHEN old_value IS NULL THEN 'INSERT'
                 WHEN new_value IS NULL THEN 'DELETE'
                 ELSE 'UPDATE'
             END;

ALTER TABLE audit_log ENABLE TRIGGER immutable;

ALTER TABLE audit_log
    ALTER COLUMN action SET NOT NULL,
    ADD CONSTRAINT audit_log_action_check
        CHECK (action IN ('INSERT', 'UPDATE', 'DELETE')),
    -- тип операции согласован с сохранёнными значениями строки
    ADD CONSTRAINT audit_log_action_values_check
        CHECK ((action = 'INSERT' AND old_value IS NULL AND new_value IS NOT NULL)
            OR (action = 'UPDATE' AND old_value IS NOT NULL AND new_value IS NOT NULL)
            OR (action = 'DELETE' AND old_value IS NOT NULL AND new_value IS NULL));

COMMENT ON COLUMN audit_log.action IS 'Тип операции: INSERT, UPDATE или DELETE (TG_OP триггера)';

-- Фильтр журнала по таблице и типу операции в /api/v1/admin/audit.
CREATE INDEX audit_log_table_action_idx ON audit_log (table_name, action);

-- Та же функция, что в миграции 0002, но теперь пишет TG_OP в action.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION audit_row() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = mai, pg_temp AS $$
DECLARE
    old_data       jsonb;
    new_data       jsonb;
    changed_fields jsonb;
    row_key        text := '';
    key_name       text;
    actor          bigint := nullif(current_setting('app.user_id', true), '')::bigint;
    reason         text   := nullif(current_setting('app.reason', true), '');
BEGIN
    IF TG_OP <> 'INSERT' THEN
        old_data := to_jsonb(OLD);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        new_data := to_jsonb(NEW);
    END IF;

    -- Обновление без изменений не пишем.
    IF TG_OP = 'UPDATE' AND old_data = new_data THEN
        RETURN NULL;
    END IF;

    -- Отметка о сверке баланса (только checked_at) — не исправление баланса.
    IF TG_TABLE_NAME = 'balances' AND TG_OP = 'UPDATE'
       AND (old_data - 'checked_at') = (new_data - 'checked_at') THEN
        RETURN NULL;
    END IF;

    -- Список изменённых полей по алфавиту.
    SELECT jsonb_agg(field ORDER BY field)
    INTO changed_fields
    FROM (
        SELECT jsonb_object_keys(coalesce(old_data, '{}'::jsonb) || coalesce(new_data, '{}'::jsonb)) AS field
    ) fields
    WHERE (old_data -> field) IS DISTINCT FROM (new_data -> field);

    -- Ключ строки: значения ключевых столбцов через двоеточие.
    FOREACH key_name IN ARRAY TG_ARGV LOOP
        IF row_key <> '' THEN
            row_key := row_key || ':';
        END IF;
        row_key := row_key || (coalesce(new_data, old_data) ->> key_name);
    END LOOP;

    -- Убираем персональные данные и технические номера транзакций.
    old_data := old_data - ARRAY['full_name', 'email', 'password_hash', 'creation_xid'];
    new_data := new_data - ARRAY['full_name', 'email', 'password_hash', 'creation_xid'];

    -- Служебные поля кладём в новое значение, а для DELETE — в старое.
    IF new_data IS NOT NULL THEN
        new_data := new_data || jsonb_build_object('_changed_fields', changed_fields);
        IF reason IS NOT NULL THEN
            new_data := new_data || jsonb_build_object('_reason', reason);
        END IF;
    ELSE
        old_data := old_data || jsonb_build_object('_changed_fields', changed_fields);
        IF reason IS NOT NULL THEN
            old_data := old_data || jsonb_build_object('_reason', reason);
        END IF;
    END IF;

    INSERT INTO audit_log (table_name, record_id, action, old_value, new_value, user_id, db_user)
    VALUES (TG_TABLE_NAME, row_key, TG_OP, old_data, new_data, actor, session_user);
    RETURN NULL;
END $$;
-- +goose StatementEnd
