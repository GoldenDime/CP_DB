-- Копия основного запроса чтения сервера на Go с позиционными параметрами PostgreSQL.
-- Нагрузочный профиль (profile.py) замеряет его план и время на нагрузочном наборе.
SELECT
    l.id,
    l.lesson_date::text,
    l.slot_no,
    to_char(t.starts_at, 'HH24:MI'),
    to_char(t.ends_at, 'HH24:MI'),
    s.name,
    l.kind::text,
    l.room,
    ARRAY (
        SELECT g.number
        FROM lesson_groups lg
            JOIN groups g ON g.id = lg.group_id
        WHERE lg.lesson_id = l.id
        ORDER BY g.number),
        l.attendance_submitted_at,
        l.attendance_version,
($3::timestamptz AT TIME ZONE 'Europe/Moscow')::date = l.lesson_date
        AND ($3::timestamptz AT TIME ZONE 'Europe/Moscow')::time >= t.starts_at
    FROM lessons l
        JOIN time_slots t USING (slot_no)
        JOIN subjects s ON s.id = l.subject_id
    WHERE l.teacher_id = $1
        AND l.lesson_date = $2::date
    ORDER BY l.slot_no,
        l.id
