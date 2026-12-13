-- Отчёт 04. Группы с посещаемостью ниже порога.
--
-- Задача: список групп, которым нужно внимание: посещаемость за период
-- ниже целевой, и насколько.
-- Приёмы: агрегация с HAVING по двум условиям (достаточно отметок
-- и процент ниже порога), count(DISTINCT) и FILTER.
--
--   psql -X -U mai_report -d mai_points -v starts_on=2026-09-01 -v ends_on=2027-02-01 \
--        -v threshold_pct=70 -v min_marks=20 -f db/reports/04_groups_below_threshold.sql
--
-- Параметры: starts_on — включительно, ends_on — не включительно
-- (без дат берётся вся история); threshold_pct — порог в процентах
-- (по умолчанию 70); min_marks — минимум отметок (по умолчанию 20).

\set ON_ERROR_STOP on

\if :{?starts_on}
\else
\set starts_on 2000-01-01
\endif
\if :{?ends_on}
\else
\set ends_on 2100-01-01
\endif
\if :{?threshold_pct}
\else
\set threshold_pct 70
\endif
\if :{?min_marks}
\else
\set min_marks 20
\endif

SELECT g.number AS group_number,
       g.course,
       count(DISTINCT f.student_id) AS students,
       count(DISTINCT f.lesson_id) AS lessons,
       count(*) AS marks,
       count(*) FILTER (WHERE f.status = 'absent') AS absences,
       round(100.0 * count(*) FILTER (WHERE f.status = 'present') / count(*), 1) AS rate_pct,
       -- на сколько процентных пунктов группа не дотягивает до порога
       round(:'threshold_pct'::numeric
             - 100.0 * count(*) FILTER (WHERE f.status = 'present') / count(*), 1) AS gap_pp
FROM mai.m_attendance_facts f
JOIN mai.m_groups g ON g.id = f.group_id
WHERE f.lesson_date >= :'starts_on'::date
  AND f.lesson_date < :'ends_on'::date
GROUP BY g.id, g.number, g.course
HAVING count(*) >= :'min_marks'::integer
   AND 100.0 * count(*) FILTER (WHERE f.status = 'present') / count(*) < :'threshold_pct'::numeric
ORDER BY gap_pp DESC, g.number;
