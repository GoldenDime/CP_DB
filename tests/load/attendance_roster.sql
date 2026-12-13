-- Копия основного запроса чтения сервера на Go с позиционными параметрами PostgreSQL.
-- Нагрузочный профиль (profile.py) замеряет его план и время на нагрузочном наборе.
WITH candidates AS (
    SELECT st.id, st.group_id
    FROM lesson_groups lg
    JOIN students st ON st.group_id = lg.group_id
    WHERE lg.lesson_id = $1
    UNION
    SELECT a.student_id, (SELECT group_id FROM students WHERE id = a.student_id)
    FROM attendances a
    WHERE a.lesson_id = $1
)
SELECT c.id,
       coalesce(a.group_id, c.group_id),
       (SELECT number FROM groups WHERE id = coalesce(a.group_id, c.group_id)) AS group_number,
       u.full_name,
       a.status::text,
       a.id IS NULL AND l.attendance_submitted_at IS NOT NULL AS is_new,
       lg.group_id IS NULL
FROM candidates c
JOIN lessons l ON l.id = $1
JOIN LATERAL (
    SELECT full_name
    FROM users
    WHERE id = c.id AND is_active
    LIMIT 1
) u ON true
LEFT JOIN attendances a ON a.lesson_id = $1 AND a.student_id = c.id
LEFT JOIN lesson_groups lg ON lg.lesson_id = $1 AND lg.group_id = c.group_id
WHERE c.id IS DISTINCT FROM $2::bigint
ORDER BY group_number, is_new, u.full_name, c.id
