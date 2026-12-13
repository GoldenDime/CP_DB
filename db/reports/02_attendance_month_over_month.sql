-- Отчёт 02. Динамика посещаемости по месяцам.
--
-- Задача: растёт ли посещаемость после запуска системы баллов — по каждой
-- группе и в целом по вузу (строка «Все группы»).
-- Приёмы: GROUP BY GROUPING SETS (группы и итог за один проход),
-- LAG() OVER (PARTITION BY ... ORDER BY month) — значение прошлого месяца.
--
--   psql -X -U mai_report -d mai_points -v starts_on=2026-09-01 -v ends_on=2027-02-01 \
--        -f db/reports/02_attendance_month_over_month.sql
--
-- Параметры: starts_on — включительно, ends_on — не включительно
-- (без дат берётся вся история). Прошлый месяц — предыдущий месяц
-- с отметками у той же группы.

\set ON_ERROR_STOP on

\if :{?starts_on}
\else
\set starts_on 2000-01-01
\endif
\if :{?ends_on}
\else
\set ends_on 2100-01-01
\endif

-- Шаг 1. Посещаемость по месяцам: набор (группа, месяц) и итог по месяцу.
-- В итоговых строках group_id = NULL.
WITH monthly AS (
    SELECT f.group_id,
           f.month,
           count(*) AS marks,
           count(*) FILTER (WHERE f.status = 'present')::numeric / count(*) AS rate
    FROM mai.m_attendance_facts f
    WHERE f.lesson_date >= :'starts_on'::date
      AND f.lesson_date < :'ends_on'::date
    GROUP BY GROUPING SETS ((f.group_id, f.month), (f.month))
),
-- Шаг 2. Значения прошлого месяца той же группы (или итога).
with_previous AS (
    SELECT m.*,
           lag(m.month) OVER w AS previous_month,
           lag(m.rate) OVER w AS previous_rate
    FROM monthly m
    WINDOW w AS (PARTITION BY m.group_id ORDER BY m.month)
)
-- Шаг 3. Номер группы и изменение в процентных пунктах.
SELECT coalesce(g.number, 'Все группы') AS group_number,
       p.month,
       p.marks,
       round(100 * p.rate, 1) AS rate_pct,
       p.previous_month,
       round(100 * p.previous_rate, 1) AS previous_rate_pct,
       round(100 * (p.rate - p.previous_rate), 1) AS change_pp
FROM with_previous p
LEFT JOIN mai.m_groups g ON g.id = p.group_id
ORDER BY p.group_id IS NOT NULL, g.number, p.month;  -- сначала строки «Все группы»
