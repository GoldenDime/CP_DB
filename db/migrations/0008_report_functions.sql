-- +goose Up
-- Миграция 0008. Функции отчётов и два представления для них.
--
-- Функции только читают данные:
--   STABLE            — не меняют БД и в одном запросе дают одинаковый результат;
--   SECURITY INVOKER  — работают с правами того, кто их вызвал (по умолчанию);
--   PARALLEL SAFE     — их можно выполнять в параллельном плане запроса.
-- Бизнес-правила, права и проведение баллов остаются в Go.
-- Ошибка 22023 (invalid_parameter_value) — неверные параметры вызова.

SET search_path = mai, pg_catalog;


-- =====================================================================
-- Представления без персональных данных
-- =====================================================================

-- Справочник групп для отчётов.
CREATE VIEW m_groups AS
SELECT g.id,
       g.number,
       g.course,
       f.name AS faculty_name
FROM groups g
JOIN faculties f ON f.id = g.faculty_id;

-- Движения баллов без ФИО, почты и кодов выдачи.
CREATE VIEW m_point_movements AS
SELECT l.id,
       l.student_id,
       l.operation_id,
       o.type,
       l.amount,
       l.created_at
FROM ledger l
JOIN operations o ON o.id = l.operation_id;


-- =====================================================================
-- attendance_rate: процент посещаемости студента за период
-- =====================================================================
-- Период [p_from, p_to] включает обе даты.
-- Формула та же, что у GET /students/me/attendance:
--   present / (present + absent) * 100, один знак после запятой.
-- Если отметок нет, результат NULL (nullif не даёт делить на ноль).
-- STRICT: при любом NULL-аргументе функция сразу возвращает NULL.

-- +goose StatementBegin
CREATE FUNCTION attendance_rate(p_student_id bigint, p_from date, p_to date)
RETURNS numeric
LANGUAGE plpgsql STABLE STRICT PARALLEL SAFE
SET search_path = mai, pg_temp AS $$
DECLARE
    result numeric;
BEGIN
    IF p_to < p_from THEN
        RAISE EXCEPTION 'attendance_rate: period end % is before start %', p_to, p_from
            USING ERRCODE = '22023';
    END IF;

    SELECT round(100.0 * count(*) FILTER (WHERE f.status = 'present') / nullif(count(*), 0), 1)
    INTO result
    FROM m_attendance_facts f
    WHERE f.student_id = p_student_id
      AND f.lesson_date BETWEEN p_from AND p_to;

    RETURN result;
END $$;
-- +goose StatementEnd


-- =====================================================================
-- semester_report: показатели семестра
-- =====================================================================
-- Период [p_starts_on, p_ends_on) в московских датах, верхняя граница не входит.
-- db/reports/semester.sql — обёртка над этой функцией для psql.
-- p_group_id = NULL — все группы. Базовые значения для сравнения
-- (p_baseline_present, p_baseline_marks) необязательны, их даёт вуз.
--
-- Результат — одна строка:
--   eligible           — студенты, активные хотя бы часть периода;
--   buyers, buyers_pct — сколько из них купили и их процент;
--   marks, present     — отметок всего и присутствий;
--   attendance_pct     — процент присутствий;
--   attendance_gain_pp — прирост к базовому значению в процентных пунктах.
-- Имена выходных столбцов совпадают с именами столбцов в запросе, поэтому
-- в начале тела стоит #variable_conflict use_column: при совпадении имени
-- имеется в виду столбец таблицы, а не выходная переменная.

-- +goose StatementBegin
CREATE FUNCTION semester_report(
    p_starts_on        date,
    p_ends_on          date,
    p_group_id         integer DEFAULT NULL,
    p_baseline_present bigint  DEFAULT NULL,
    p_baseline_marks   bigint  DEFAULT NULL)
RETURNS TABLE (
    eligible           bigint,
    buyers             bigint,
    buyers_pct         numeric,
    marks              bigint,
    present            bigint,
    attendance_pct     numeric,
    attendance_gain_pp numeric)
LANGUAGE plpgsql STABLE PARALLEL SAFE
SET search_path = mai, pg_temp AS $$
#variable_conflict use_column
BEGIN
    -- Проверка параметров: период не пустой, базовые значения либо
    -- не заданы оба, либо 0 <= present <= marks.
    IF p_starts_on IS NULL OR p_ends_on IS NULL OR p_starts_on >= p_ends_on
       OR NOT ((p_baseline_present IS NULL AND p_baseline_marks IS NULL)
               OR (p_baseline_present BETWEEN 0 AND p_baseline_marks) IS TRUE) THEN
        RAISE EXCEPTION 'Invalid semester bounds or baseline counts' USING ERRCODE = '22023';
    END IF;

    RETURN QUERY
    WITH bounds AS (
        -- Границы периода как моменты времени по Москве.
        SELECT p_starts_on::timestamp AT TIME ZONE 'Europe/Moscow' AS starts_at,
               p_ends_on::timestamp AT TIME ZONE 'Europe/Moscow' AS ends_at
    ), eligible_students AS (
        -- Интервал активности пересекается с периодом.
        SELECT DISTINCT i.student_id
        FROM m_student_active_intervals i
        CROSS JOIN bounds b
        WHERE i.starts_at < b.ends_at
          AND (i.ends_at IS NULL OR i.ends_at > b.starts_at)
    ), purchasers AS (
        -- Покупка в периоде, не отменённая до его конца.
        -- Возврат после выдачи факт покупки не отменяет.
        SELECT DISTINCT p.student_id
        FROM m_paid_order_dates p
        JOIN eligible_students e USING (student_id)
        CROSS JOIN bounds b
        WHERE p.placed_at >= b.starts_at
          AND p.placed_at < b.ends_at
          AND (p.cancelled_at IS NULL OR p.cancelled_at >= b.ends_at)
    ), purchases AS (
        SELECT count(*) AS eligible,
               count(p.student_id) AS buyers
        FROM eligible_students e
        LEFT JOIN purchasers p USING (student_id)
    ), attendance AS (
        -- Группа берётся из отметки, то есть историческая.
        SELECT count(*) AS marks,
               count(*) FILTER (WHERE f.status = 'present') AS present
        FROM m_attendance_facts f
        WHERE f.lesson_date >= p_starts_on
          AND f.lesson_date < p_ends_on
          AND (p_group_id IS NULL OR f.group_id = p_group_id)
    )
    SELECT pu.eligible,
           pu.buyers,
           round(100.0 * pu.buyers / nullif(pu.eligible, 0), 1),
           a.marks,
           a.present,
           round(100.0 * a.present / nullif(a.marks, 0), 1),
           round(100.0 * a.present / nullif(a.marks, 0)
                 - 100.0 * p_baseline_present / nullif(p_baseline_marks, 0), 1)
    FROM purchases pu
    CROSS JOIN attendance a;
END $$;
-- +goose StatementEnd


GRANT SELECT ON m_groups, m_point_movements TO mai_report, mai_app;
GRANT EXECUTE ON FUNCTION
    attendance_rate(bigint, date, date),
    semester_report(date, date, integer, bigint, bigint)
TO mai_report, mai_app;
