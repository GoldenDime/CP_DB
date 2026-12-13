-- Справочные данные: параметры П-1…П-4, роли сотрудников и сетка пар.
--
-- Запускает mai_migrator сразу после миграций, до регистрации первого
-- пользователя. Повторный запуск ничего не меняет: ON CONFLICT DO NOTHING
-- пропускает строки, которые уже есть.
--
--   psql -U mai_migrator -d mai_points -v ON_ERROR_STOP=1 -f db/seed/reference.sql

SET search_path = mai;

BEGIN;
SET LOCAL ROLE mai_owner;

-- Параметры системы (значения по ФТ).
INSERT INTO parameters (code, value) VALUES
    ('points_per_lesson',   '1'),                     -- П-1: баллы за посещённую пару
    ('email_domains',       'mai.education,mai.ru'),  -- П-2: домены почты, первый — для студентов
    ('return_days',         '14'),                    -- П-3: дней на возврат товара
    ('code_window_minutes', '15')                     -- П-4: срок действия кода подтверждения
ON CONFLICT (code) DO NOTHING;

-- Роли сотрудников. Студент ролью не является.
INSERT INTO roles (code, name) VALUES
    ('teacher', 'Преподаватель'),
    ('shop',    'Сотрудник магазина'),
    ('admin',   'Администратор системы')
ON CONFLICT (code) DO NOTHING;

-- Сетка пар МАИ.
INSERT INTO time_slots (slot_no, starts_at, ends_at) VALUES
    (1, '09:00', '10:30'),
    (2, '10:45', '12:15'),
    (3, '13:00', '14:30'),
    (4, '14:45', '16:15'),
    (5, '16:30', '18:00'),
    (6, '18:15', '19:45'),
    (7, '20:00', '21:30')
ON CONFLICT (slot_no) DO NOTHING;

COMMIT;
