-- Изолированный набор для нагрузочных проверок и замера индексов.
--
-- 200 групп по 25 студентов (5 000 студентов), 500 преподавателей,
-- 10 сотрудников магазина, вчерашний день с отмеченными занятиями
-- и сегодняшние лекции потоками. Для каждого пользователя создаётся сессия.
-- Переменную session_seed (случайную при каждом запуске) передаёт
-- tests/load/run.py: из неё и id пользователя получается токен сессии.

\set ON_ERROR_STOP on

BEGIN;
SET LOCAL ROLE mai_owner;
SET LOCAL search_path = mai, pg_catalog;

-- Институт и 200 групп LOAD-1 … LOAD-200.
INSERT INTO faculties (name) VALUES ('Local load institute');

INSERT INTO groups (number, course, faculty_id)
SELECT format('LOAD-%s', g),
       1,
       (SELECT id FROM faculties WHERE name = 'Local load institute')
FROM generate_series(1, 200) g;

-- 5 000 студентов s1 … s5000. Студенты 1–25 — в LOAD-1, 26–50 — в LOAD-2 и т. д.
INSERT INTO users (email, full_name, password_hash, consent_at, consent_version)
SELECT format('s%s@students.fixture.invalid', i), 'Sample Student', 'load-fixture', now(), 'test'
FROM generate_series(1, 5000) i;

INSERT INTO students (id, group_id)
SELECT u.id, g.id
FROM users u
JOIN groups g ON g.number = 'LOAD-' || (((substring(u.email FROM '^s([0-9]+)')::int - 1) / 25) + 1)::text;

INSERT INTO balances (student_id)
SELECT id FROM students;

-- 500 преподавателей t1 … t500 и 10 сотрудников магазина w1 … w10.
INSERT INTO users (email, full_name, password_hash, consent_at, consent_version)
SELECT format('t%s@staff.fixture.invalid', i), 'Sample Teacher', 'load-fixture', now(), 'test'
FROM generate_series(1, 500) i;

INSERT INTO users (email, full_name, password_hash, consent_at, consent_version)
SELECT format('w%s@staff.fixture.invalid', i), 'Sample Staff', 'load-fixture', now(), 'test'
FROM generate_series(1, 10) i;

INSERT INTO user_roles (user_id, role_id)
SELECT u.id, r.id
FROM users u
JOIN roles r ON (u.email LIKE 't%@staff.%' AND r.code = 'teacher')
             OR (u.email LIKE 'w%@staff.%' AND r.code = 'shop');

-- Записи расписания load-t1 … load-t500, связанные с аккаунтами.
INSERT INTO teachers (full_name, mai_code, user_id)
SELECT u.full_name, 'load-' || split_part(email, '@', 1), u.id
FROM users u
WHERE u.email LIKE 't%@staff.%';

INSERT INTO subjects (name) VALUES ('Load course');

-- Дополнительная пара 8 в полночь: сегодняшние лекции уже идут при любом времени запуска.
INSERT INTO time_slots (slot_no, starts_at, ends_at) VALUES (8, '00:00', '00:30');

-- Вчера: преподаватель tN (N ≤ 200) провёл практику у группы LOAD-N.
INSERT INTO lessons (lesson_date, kind, teacher_id, subject_id, slot_no, attendance_submitted_at, attendance_version)
SELECT current_date - 1, 'practice', t.id, s.id, 1, now() - interval '1 day', 1
FROM teachers t
JOIN subjects s ON s.name = 'Load course'
WHERE substring(t.mai_code FROM '[0-9]+')::int <= 200;

INSERT INTO lesson_groups
SELECT l.id, g.id
FROM lessons l
JOIN teachers t ON l.teacher_id = t.id
JOIN groups g ON g.number = 'LOAD-' || substring(t.mai_code FROM '[0-9]+');

-- Все студенты присутствовали, каждому начислено 10 баллов.
INSERT INTO attendances (lesson_id, group_id, student_id, status)
SELECT lg.lesson_id, lg.group_id, st.id, 'present'
FROM lesson_groups lg
JOIN students st ON st.group_id = lg.group_id;

INSERT INTO operations (type, student_id, attendance_id, user_id, idempotency_key, created_at)
SELECT 'attendance_award', a.student_id, a.id, t.user_id, gen_random_uuid(), now() - interval '1 day'
FROM attendances a
JOIN lessons l ON a.lesson_id = l.id
JOIN teachers t ON t.id = l.teacher_id;

INSERT INTO ledger (student_id, operation_id, amount)
SELECT student_id, id, 10
FROM operations;

-- Сегодня: каждый из 500 преподавателей читает лекцию на паре 8.
INSERT INTO lessons (lesson_date, kind, teacher_id, subject_id, slot_no)
SELECT current_date, 'lecture', t.id, s.id, 8
FROM teachers t
JOIN subjects s ON s.name = 'Load course';

-- Состав потока: у каждого 20-го преподавателя 6 групп, у преподавателей
-- с остатком 1–5 от деления на 20 — 3 группы, у остальных — одна.
-- extra — сдвиг номера группы от собственной группы преподавателя.
INSERT INTO lesson_groups
SELECT l.id, g.id
FROM lessons l
JOIN teachers t ON l.teacher_id = t.id
CROSS JOIN LATERAL (SELECT substring(t.mai_code FROM '[0-9]+')::int AS i) n
CROSS JOIN LATERAL generate_series(0, CASE
                                          WHEN n.i % 20 = 0 THEN 5
                                          WHEN n.i % 20 BETWEEN 1 AND 5 THEN 2
                                          ELSE 0
                                      END) extra
JOIN groups g ON g.number = 'LOAD-' || (((n.i - 1 + extra) % 200) + 1)::text
WHERE l.slot_no = 8;

-- Товары: почти бесконечный, последний экземпляр и товар ровно на весь баланс.
INSERT INTO products (name, price, stock) VALUES
    ('Load mug', 1, 10000000),
    ('Last item', 1, 1),
    ('One balance', 10, 500);

-- Сессия для каждого пользователя. В БД хранится sha256 от токена,
-- а токен — sha256 от session_seed и id.
INSERT INTO sessions (token_hash, user_id, expires_at)
SELECT sha256(sha256(convert_to(:'session_seed' || id::text, 'UTF8'))), id, now() + interval '1 day'
FROM users;

COMMIT;

-- Свежая статистика для планировщика.
ANALYZE users, students, groups, teachers, lessons, lesson_groups, attendances,
        balances, operations, ledger, products, orders, order_events, sessions;
