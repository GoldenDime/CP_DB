-- +goose Up
-- Миграция 0003. Представления.
--
-- v_*  — представления для сервера на Go (экраны и API).
-- m_*  — метрики для отчётов, их читает роль mai_report.
-- Представления только читают данные и ничего не меняют.
--
-- Учебный семестр (term) определяется по дате занятия:
--   сентябрь–декабрь → '<год>-autumn';
--   январь           → '<прошлый год>-autumn' (сессия осеннего семестра);
--   февраль–август   → '<год>-spring'.

SET search_path = mai, pg_catalog;


-- =====================================================================
-- Представления для сервера
-- =====================================================================

-- История баллов студента: одна строка на операцию с суммой её проводок
-- и ссылкой на операцию-отмену, если она есть.
CREATE VIEW v_point_history AS
SELECT o.id AS operation_id,
       o.student_id,
       o.type,
       o.created_at,
       sums.amount,
       o.original_operation_id,
       compensation.id AS compensation_operation_id
FROM operations o
-- LATERAL: подзапрос считается для каждой операции o отдельно
JOIN LATERAL (
    SELECT sum(amount) AS amount
    FROM ledger
    WHERE operation_id = o.id
) sums ON true
LEFT JOIN operations compensation ON compensation.original_operation_id = o.id;

-- Заказы с товаром, студентом и текущим статусом.
-- Статус — событие с наибольшей ревизией.
CREATE VIEW v_orders AS
SELECT o.id,
       o.pickup_code,
       o.purchase_price,
       o.created_at,
       o.student_id,
       o.product_id,
       p.name AS product_name,
       u.full_name AS student_name,
       g.number AS group_number,
       placed.occurred_at AS placed_at,
       latest.event_type AS status,
       latest.occurred_at AS status_at,
       latest.revision
FROM orders o
JOIN products p ON p.id = o.product_id
JOIN users u ON u.id = o.student_id
JOIN students st ON st.id = o.student_id
JOIN groups g ON g.id = st.group_id
JOIN order_events placed ON placed.order_id = o.id AND placed.event_type = 'placed'
JOIN LATERAL (
    SELECT event_type, occurred_at, revision
    FROM order_events
    WHERE order_id = o.id
    ORDER BY revision DESC
    LIMIT 1
) latest ON true;

-- Аккаунты с ролью teacher, ещё не связанные с записью расписания.
CREATE VIEW v_unlinked_teacher_accounts AS
SELECT u.id AS user_id,
       u.full_name,
       u.email,
       ur.assigned_at
FROM users u
JOIN user_roles ur ON ur.user_id = u.id
JOIN roles r ON r.id = ur.role_id
WHERE r.code = 'teacher'
  AND NOT EXISTS (SELECT 1 FROM teachers WHERE user_id = u.id);


-- =====================================================================
-- Метрики посещаемости
-- =====================================================================

-- Базовые факты: отметка + дата, семестр, месяц, день недели, пара.
CREATE VIEW m_attendance_facts AS
SELECT a.id,
       a.student_id,
       a.group_id,
       a.status,
       a.marked_at,
       le.id AS lesson_id,
       le.lesson_date,
       CASE
           WHEN extract(month FROM le.lesson_date) >= 9
               THEN extract(year FROM le.lesson_date)::int || '-autumn'
           WHEN extract(month FROM le.lesson_date) = 1
               THEN (extract(year FROM le.lesson_date)::int - 1) || '-autumn'
           ELSE extract(year FROM le.lesson_date)::int || '-spring'
       END AS term,
       date_trunc('month', le.lesson_date)::date AS month,
       extract(isodow FROM le.lesson_date)::int AS weekday,  -- 1 = понедельник
       le.slot_no,
       le.subject_id,
       le.teacher_id
FROM attendances a
JOIN lessons le ON le.id = a.lesson_id;

-- =====================================================================
-- Интервалы, когда студент был активен
-- =====================================================================
-- Строится по журналу изменений:
--   1) enrolments — когда появилась запись students (первое зачисление);
--   2) changes    — каждое изменение users.is_active после зачисления;
--      lead() берёт время следующего изменения того же студента,
--      это и есть конец текущего интервала;
--   3) оставляем только интервалы, где студент активен.
-- Перевод в другую группу не меняет дату первого зачисления.

CREATE VIEW m_student_active_intervals AS
WITH enrolments AS (
    SELECT record_id::bigint AS student_id,
           min(changed_at) AS enrolled_at
    FROM audit_log
    WHERE table_name = 'students'
      AND old_value IS NULL
      AND new_value IS NOT NULL
    GROUP BY record_id
), changes AS (
    SELECT e.student_id,
           e.enrolled_at,
           l.changed_at,
           (l.new_value ->> 'is_active')::boolean AS is_active,
           lead(l.changed_at) OVER (PARTITION BY e.student_id ORDER BY l.changed_at, l.id) AS ends_at
    FROM enrolments e
    JOIN audit_log l ON l.table_name = 'users' AND l.record_id = e.student_id::text
    WHERE l.new_value IS NOT NULL
      AND l.new_value -> 'is_active' IS DISTINCT FROM l.old_value -> 'is_active'
)
SELECT student_id,
       greatest(changed_at, enrolled_at) AS starts_at,
       ends_at
FROM changes
WHERE is_active
  AND (ends_at IS NULL OR ends_at > greatest(changed_at, enrolled_at));


-- =====================================================================
-- Оплаченные заказы
-- =====================================================================
-- Только даты: отчётные роли не видят кодов выдачи, ФИО и почты.
-- Заказ считается оплаченным, если у его покупки есть списание.

CREATE VIEW m_paid_order_dates AS
SELECT o.student_id,
       o.created_at AS placed_at,
       c.occurred_at AS cancelled_at
FROM orders o
JOIN operations op ON op.order_id = o.id AND op.type = 'order_purchase'
LEFT JOIN order_events c ON c.order_id = o.id AND c.event_type = 'cancelled'
WHERE EXISTS (SELECT FROM ledger le WHERE le.operation_id = op.id AND le.amount < 0);


-- =====================================================================
-- Продажи по товарам
-- =====================================================================
-- Выдача и возврат относятся каждый к своему месяцу по Москве.
-- Поэтому в месяце возврата чистые продажи могут быть отрицательными.

CREATE VIEW m_sales_by_product AS
SELECT date_trunc('month', e.occurred_at AT TIME ZONE 'Europe/Moscow')::date AS month,
       p.id AS product_id,
       p.name,
       count(*) FILTER (WHERE e.event_type = 'issued') AS issued,
       count(*) FILTER (WHERE e.event_type = 'returned') AS returned,
       sum(CASE WHEN e.event_type = 'issued' THEN 1 ELSE -1 END) AS net_sold,
       sum(CASE WHEN e.event_type = 'issued' THEN o.purchase_price ELSE -o.purchase_price END) AS net_points
FROM order_events e
JOIN orders o ON o.id = e.order_id
JOIN products p ON p.id = o.product_id
WHERE e.event_type IN ('issued', 'returned')
GROUP BY 1, p.id, p.name;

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
-- Материализованное представление посещаемости по месяцам
-- =====================================================================
-- Отчёт читают часто (деканат, панель администратора), а данные за
-- прошедшие месяцы почти не меняются. Поэтому результат агрегации
-- хранится как таблица и пересчитывается по расписанию, а не при каждом
-- запросе. Цена — данные отстают от отметок до следующего обновления;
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
