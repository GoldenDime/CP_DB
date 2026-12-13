-- Отчёт 03. Накопленный баланс одного студента.
--
-- Задача: объяснить студенту или поддержке, как сложился баланс: когда
-- баллы начислялись и тратились, когда после отмены начисления появился
-- долг (БП-22). Последнее значение накопленного итога равно балансу.
-- Приёмы: SUM() OVER (ORDER BY ... ROWS UNBOUNDED PRECEDING) — нарастающий
-- итог, ROW_NUMBER() OVER — номер движения. Окно считается по всей
-- истории, а фильтр периода применяется потом, поэтому итог верный.
--
--   psql -X -U mai_report -d mai_points -v student_id=42 \
--        -f db/reports/03_running_balance.sql
--
-- Параметры: student_id — обязательный; starts_on (включительно)
-- и ends_on (не включительно) ограничивают показанные строки.

\set ON_ERROR_STOP on

\if :{?starts_on}
\else
\set starts_on 2000-01-01
\endif
\if :{?ends_on}
\else
\set ends_on 2100-01-01
\endif

-- Шаг 1. Вся история студента с номером движения и нарастающим итогом.
WITH history AS (
    SELECT m.id,
           m.created_at,
           m.type,
           m.amount,
           row_number() OVER w AS movement_no,
           sum(m.amount) OVER (w ROWS UNBOUNDED PRECEDING) AS running_balance
    FROM mai.m_point_movements m
    WHERE m.student_id = :'student_id'::bigint
    WINDOW w AS (ORDER BY m.created_at, m.id)
)
-- Шаг 2. Строки выбранного периода с понятным названием движения.
SELECT h.movement_no,
       h.created_at AT TIME ZONE 'Europe/Moscow' AS moscow_time,
       CASE h.type
           WHEN 'attendance_award'    THEN 'Начисление за посещение'
           WHEN 'attendance_reversal' THEN 'Отмена начисления'
           WHEN 'order_purchase'      THEN 'Покупка'
           WHEN 'order_cancel'        THEN 'Отмена заказа'
           WHEN 'order_refund'        THEN 'Возврат товара'
       END AS movement,
       h.amount,
       h.running_balance,
       greatest(-h.running_balance, 0) AS debt   -- долг, если итог ниже нуля
FROM history h
WHERE h.created_at >= (:'starts_on'::date)::timestamp AT TIME ZONE 'Europe/Moscow'
  AND h.created_at < (:'ends_on'::date)::timestamp AT TIME ZONE 'Europe/Moscow'
ORDER BY h.movement_no;
