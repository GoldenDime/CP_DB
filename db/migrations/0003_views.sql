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

-- Проводки вместе с типом и основанием операции.
CREATE VIEW v_movements AS
SELECT l.id,
       l.operation_id,
       l.student_id,
       l.amount,
       l.created_at,
       o.type,
       o.attendance_id,
       o.order_id,
       o.original_operation_id
FROM ledger l
JOIN operations o ON o.id = l.operation_id;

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

-- Занятия с временем пары, предметом и списком групп через запятую.
CREATE VIEW v_lessons AS
SELECT le.id,
       le.lesson_date,
       le.kind,
       le.room,
       le.mai_code,
       le.teacher_id,
       le.subject_id,
       le.slot_no,
       le.attendance_submitted_at,
       le.attendance_version,
       ts.starts_at,
       ts.ends_at,
       t.user_id AS teacher_user_id,
       s.name AS subject_name,
       (SELECT string_agg(g.number, ', ' ORDER BY g.number)
        FROM lesson_groups lg
        JOIN groups g ON g.id = lg.group_id
        WHERE lg.lesson_id = le.id) AS group_numbers
FROM lessons le
JOIN time_slots ts USING (slot_no)
JOIN teachers t ON t.id = le.teacher_id
JOIN subjects s ON s.id = le.subject_id;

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

-- Посещаемость студента: отметка, семестр и баллы за неё
-- (сумма начисления и возможной отмены).
CREATE VIEW v_student_attendance AS
SELECT a.id,
       a.student_id,
       le.lesson_date,
       CASE
           WHEN extract(month FROM le.lesson_date) >= 9
               THEN extract(year FROM le.lesson_date)::int || '-autumn'
           WHEN extract(month FROM le.lesson_date) = 1
               THEN (extract(year FROM le.lesson_date)::int - 1) || '-autumn'
           ELSE extract(year FROM le.lesson_date)::int || '-spring'
       END AS term,
       le.slot_no,
       s.name AS subject_name,
       le.kind,
       a.status,
       coalesce((SELECT sum(l.amount)
                 FROM operations o
                 JOIN ledger l ON l.operation_id = o.id
                 WHERE o.attendance_id = a.id), 0) AS points
FROM attendances a
JOIN lessons le ON le.id = a.lesson_id
JOIN subjects s ON s.id = le.subject_id;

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
-- На этом представлении построены остальные метрики посещаемости.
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

-- Посещаемость группы по месяцам, процент с одним знаком.
-- (status = 'present')::int даёт 1 или 0, среднее — доля присутствий.
CREATE VIEW m_attendance_by_group_month AS
SELECT g.number AS group_number,
       f.month,
       count(*) AS marks,
       count(*) FILTER (WHERE status = 'present') AS present,
       round(100.0 * avg((status = 'present')::int), 1) AS rate_pct
FROM m_attendance_facts f
JOIN groups g ON g.id = f.group_id
GROUP BY g.number, f.month;

-- Хронические прогульщики: студенты с посещаемостью ниже 50 %
-- среди тех, у кого за семестр не меньше 10 отметок.
CREATE VIEW m_chronic_absentees AS
SELECT term,
       count(*) AS students,
       count(*) FILTER (WHERE rate < 0.5) AS chronic,
       round(100.0 * count(*) FILTER (WHERE rate < 0.5) / count(*), 1) AS chronic_pct
FROM (
    SELECT term,
           student_id,
           avg((status = 'present')::int) AS rate,
           count(*) AS marks
    FROM m_attendance_facts
    GROUP BY term, student_id
) x
WHERE marks >= 10
GROUP BY term;

-- Посещаемость по дню недели и номеру пары.
CREATE VIEW m_attendance_by_slot AS
SELECT term,
       weekday,
       slot_no,
       count(*) AS marks,
       round(100.0 * avg((status = 'present')::int), 1) AS rate_pct
FROM m_attendance_facts
GROUP BY term, weekday, slot_no;

-- История изменений параметров из журнала.
CREATE VIEW m_parameter_changes AS
SELECT changed_at,
       record_id AS code,
       old_value ->> 'value' AS old_value,
       new_value ->> 'value' AS new_value
FROM audit_log
WHERE table_name = 'parameters';

-- Качество отметок по месяцам: доля исправленных отметок
-- и доля занятий без единого пропуска.
CREATE VIEW m_marking_quality AS
SELECT f.month,
       count(DISTINCT f.lesson_id) AS lessons,
       round(100.0 * count(DISTINCT f.id) FILTER (
                 WHERE EXISTS (SELECT 1
                               FROM operations
                               WHERE attendance_id = f.id
                                 AND type = 'attendance_reversal'))
             / count(DISTINCT f.id), 2) AS corrected_marks_pct,
       round(100.0 * (count(DISTINCT f.lesson_id)
                      - count(DISTINCT f.lesson_id) FILTER (WHERE status = 'absent'))
             / count(DISTINCT f.lesson_id), 1) AS lessons_without_absent_pct
FROM m_attendance_facts f
GROUP BY f.month;


-- =====================================================================
-- Метрики баллов и магазина
-- =====================================================================

-- Сколько баллов заработано и потрачено по месяцам.
CREATE VIEW m_points_flow AS
SELECT date_trunc('month', created_at)::date AS month,
       sum(amount) FILTER (WHERE type IN ('attendance_award', 'attendance_reversal')) AS earned,
       -sum(amount) FILTER (WHERE type IN ('order_purchase', 'order_cancel', 'order_refund')) AS spent
FROM v_movements
GROUP BY 1;

-- Доля студентов, совершивших хотя бы одну покупку, и медиана дней
-- от регистрации до первой неотменённой покупки.
CREATE VIEW m_purchasers AS
SELECT count(*) AS students,
       count(first_order) AS purchasers,
       round(100.0 * count(first_order) / nullif(count(*), 0), 1) AS purchasers_pct,
       percentile_cont(0.5) WITHIN GROUP (
           ORDER BY extract(epoch FROM first_order - created_at) / 86400
       ) AS median_days_to_first_purchase
FROM (
    SELECT u.created_at,
           (SELECT min(placed_at)
            FROM v_orders
            WHERE student_id = st.id
              AND status <> 'cancelled') AS first_order
    FROM students st
    JOIN users u ON u.id = st.id
) x;

-- Время от оформления до выдачи заказа, в часах.
CREATE VIEW m_pickup_time AS
SELECT date_trunc('month', p.occurred_at)::date AS month,
       count(*) AS issued,
       round(avg(extract(epoch FROM i.occurred_at - p.occurred_at) / 3600)::numeric, 1) AS avg_hours,
       percentile_cont(0.5) WITHIN GROUP (
           ORDER BY extract(epoch FROM i.occurred_at - p.occurred_at) / 3600
       ) AS median_hours
FROM order_events p
JOIN order_events i ON i.order_id = p.order_id AND i.event_type = 'issued'
WHERE p.event_type = 'placed'
GROUP BY 1;

-- Продажи по товарам. Миграция 0007 заменяет это представление:
-- выдача и возврат относятся каждый к своему месяцу.
CREATE VIEW m_sales_by_product AS
SELECT date_trunc('month', i.occurred_at)::date AS month,
       pr.id AS product_id,
       pr.name,
       count(*) AS issued,
       count(r.id) AS returned,
       count(*) - count(r.id) AS net_sold,
       sum(o.purchase_price) FILTER (WHERE r.id IS NULL) AS net_points
FROM order_events i
JOIN orders o ON o.id = i.order_id
JOIN products pr ON pr.id = o.product_id
LEFT JOIN order_events r ON r.order_id = o.id AND r.event_type = 'returned'
WHERE i.event_type = 'issued'
GROUP BY 1, pr.id, pr.name;

-- Состояние ассортимента: сколько товаров в продаже, сколько из них
-- закончилось и сколько покупали за последние 30 дней.
CREATE VIEW m_assortment AS
SELECT count(*) FILTER (WHERE on_sale) AS on_sale,
       count(*) FILTER (WHERE on_sale AND stock = 0) AS on_sale_out_of_stock,
       round(100.0 * count(*) FILTER (WHERE on_sale AND stock = 0)
             / nullif(count(*) FILTER (WHERE on_sale), 0), 1) AS out_of_stock_pct,
       round(100.0 * count(*) FILTER (
                 WHERE on_sale
                   AND EXISTS (SELECT 1
                               FROM v_orders
                               WHERE product_id = products.id
                                 AND placed_at >= now() - interval '30 days'))
             / nullif(count(*) FILTER (WHERE on_sale), 0), 1) AS bought_last_30d_pct
FROM products;


-- =====================================================================
-- Технические метрики
-- =====================================================================

-- Сколько балансов исправила почасовая сверка.
CREATE VIEW m_balance_mismatches AS
SELECT date_trunc('month', changed_at)::date AS month,
       count(*) AS mismatches
FROM audit_log
WHERE table_name = 'balances'
  AND new_value ->> '_reason' = 'reconcile'
GROUP BY 1;

-- Дисциплина отметок: доля прошедших занятий с отправленной ведомостью
-- и доля ведомостей, отправленных до полуночи по Москве в день занятия.
CREATE VIEW m_marking_discipline AS
SELECT date_trunc('month', lesson_date)::date AS month,
       count(*) AS lessons,
       round(100.0 * count(*) FILTER (WHERE attendance_submitted_at IS NOT NULL) / count(*), 1) AS marked_pct,
       round(100.0 * count(*) FILTER (
                 WHERE attendance_submitted_at < ((lesson_date + 1)::timestamp AT TIME ZONE 'Europe/Moscow'))
             / count(*), 1) AS marked_same_day_pct
FROM lessons
WHERE lesson_date < current_date
GROUP BY 1;

-- Активные преподаватели: связанные с аккаунтом и имевшие занятия
-- за последние 14 дней, и сколько из них отмечали посещаемость.
CREATE VIEW m_active_teachers AS
SELECT count(*) AS linked_teachers_with_lessons,
       count(*) FILTER (
           WHERE EXISTS (SELECT 1
                         FROM lessons
                         WHERE teacher_id = t.id
                           AND attendance_submitted_at IS NOT NULL
                           AND lesson_date >= current_date - 14)) AS marking_teachers
FROM teachers t
WHERE user_id IS NOT NULL
  AND EXISTS (SELECT 1
              FROM lessons
              WHERE teacher_id = t.id
                AND lesson_date >= current_date - 14
                AND lesson_date < current_date);

-- Ручные исправления доступа: смены ролей и привязки преподавателей.
CREATE VIEW m_access_fixes AS
SELECT date_trunc('month', changed_at)::date AS month,
       count(*) FILTER (WHERE table_name = 'user_roles') AS role_changes,
       count(*) FILTER (WHERE table_name = 'teachers'
                          AND old_value ->> 'user_id' IS DISTINCT FROM new_value ->> 'user_id') AS manual_links
FROM audit_log
WHERE table_name IN ('user_roles', 'teachers')
GROUP BY 1;
