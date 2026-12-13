-- Отчёт 01. Рейтинг групп по посещаемости за период.
--
-- Задача: какие группы ходят на пары лучше всего и насколько каждая
-- отличается от среднего. Деканат видит, кого поощрить и где система
-- баллов работает слабее.
-- Приёмы: GROUP BY + HAVING (минимальная выборка), RANK() OVER (место),
-- RANK() OVER (PARTITION BY course) (место среди своего курса),
-- avg() OVER () (среднее по всем группам без отдельного запроса).
--
--   psql -X -U mai_report -d mai_points -v starts_on=2026-09-01 -v ends_on=2027-02-01 \
--        -v min_marks=20 -f db/reports/01_group_attendance_rank.sql
--
-- Параметры: starts_on — включительно, ends_on — не включительно
-- (без дат берётся вся история); min_marks (по умолчанию 20) — группы
-- с меньшим числом отметок в рейтинг не попадают.

\set ON_ERROR_STOP on

-- Значения по умолчанию, если параметр не передан.
\if :{?starts_on}
\else
\set starts_on 2000-01-01
\endif
\if :{?ends_on}
\else
\set ends_on 2100-01-01
\endif
\if :{?min_marks}
\else
\set min_marks 20
\endif

-- Шаг 1. Посещаемость каждой группы за период.
WITH by_group AS (
    SELECT f.group_id,
           count(*) AS marks,
           count(*) FILTER (WHERE f.status = 'present') AS present,
           count(*) FILTER (WHERE f.status = 'present')::numeric / count(*) AS rate
    FROM mai.m_attendance_facts f
    WHERE f.lesson_date >= :'starts_on'::date
      AND f.lesson_date < :'ends_on'::date
    GROUP BY f.group_id
    HAVING count(*) >= :'min_marks'::integer
)
-- Шаг 2. Места и отклонение от среднего.
SELECT rank() OVER (ORDER BY b.rate DESC) AS place,
       rank() OVER (PARTITION BY g.course ORDER BY b.rate DESC) AS place_in_course,
       g.number AS group_number,
       g.course,
       b.marks,
       b.present,
       round(100 * b.rate, 1) AS rate_pct,
       round(100 * (b.rate - avg(b.rate) OVER ()), 1) AS vs_average_pp
FROM by_group b
JOIN mai.m_groups g ON g.id = b.group_id
ORDER BY place, g.number;
