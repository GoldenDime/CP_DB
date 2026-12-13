-- Семестровые показатели: обёртка над функцией mai.semester_report для psql.
--
--   psql -U mai_report -d mai_points -v starts_on=2026-09-01 -v ends_on=2027-02-01 \
--        -f db/reports/semester.sql
--
-- Параметры:
--   starts_on, ends_on — период, верхняя дата не включается;
--   group_id           — необязательный, 0 = все группы; фильтрует
--                        посещаемость по группе в отметке, доля покупателей
--                        считается по всему вузу;
--   baseline_present, baseline_marks — необязательные сопоставимые значения
--                        вуза; без них или при нулевом знаменателе
--                        attendance_gain_pp = NULL;
--   save_result        — необязательный префикс: сохранить результат
--                        в переменные psql (так делает тест).
-- При неверных датах или базовых значениях функция вернёт ошибку 22023.

\set ON_ERROR_STOP on

-- Значения по умолчанию. Пустая строка превратится в NULL через nullif.
\if :{?group_id}
\else
\set group_id 0
\endif
\if :{?baseline_present}
\else
\set baseline_present ''
\endif
\if :{?baseline_marks}
\else
\set baseline_marks ''
\endif

SELECT *
FROM mai.semester_report(
    :'starts_on'::date,
    :'ends_on'::date,
    nullif(:'group_id'::integer, 0),
    nullif(:'baseline_present', '')::bigint,
    nullif(:'baseline_marks', '')::bigint)
\g
\if :{?save_result}
\gset :save_result
\endif
