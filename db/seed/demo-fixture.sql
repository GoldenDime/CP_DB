-- Демо-набор: справочные данные из CSV и история вокруг текущей даты.
--
-- Выполняется в одной транзакции под mai_owner после двух шагов:
--   1) demo-staging.sql создал временные таблицы demo_*;
--   2) COPY загрузил в них файлы db/seed/demo/*.csv.
-- Эти шаги делает demo.sql (для psql) или bsserver init (сервер на Go).
-- Нужна чистая БД.
--
-- План файла:
--   1. Проверка ссылок между CSV-файлами.
--   2. Перенос справочников в таблицы схемы.
--   3. Расписание на четыре недели вокруг текущей даты.
--   4. Вспомогательные функции проведения баллов и заказа.
--   5. История посещаемости: отметки, начисления, исправления.
--   6. История магазина: заказы во всех состояниях.
--   7. Задолженность одного студента (БП-22).
--
-- Баланс меняет только триггер ledger_apply, журнал пишут триггеры аудита.
-- «Случайные» значения получены из хеша текста, поэтому при каждой
-- загрузке в один и тот же день данные получаются одинаковыми.


-- =====================================================================
-- 1. Проверка ссылок между CSV-файлами
-- =====================================================================
-- INSERT ... JOIN молча пропустил бы строку с неизвестным ключом,
-- поэтому сначала собираем все ошибки и показываем их одним сообщением.

DO $$
DECLARE
    problems text;
BEGIN
    SELECT string_agg(DISTINCT problem, E'\n' ORDER BY problem)
    INTO problems
    FROM (
        SELECT 'groups.csv: неизвестный faculty_code ' || g.faculty_code
        FROM demo_groups g
        WHERE NOT EXISTS (SELECT FROM demo_faculties f WHERE f.mai_code = g.faculty_code)

        UNION ALL
        SELECT 'students.csv: нет строки в users.csv для ' || s.email
        FROM demo_students s
        WHERE NOT EXISTS (SELECT FROM demo_users u WHERE u.email = s.email)

        UNION ALL
        SELECT 'students.csv: неизвестный group_number ' || s.group_number
        FROM demo_students s
        WHERE NOT EXISTS (SELECT FROM demo_groups g WHERE g.number = s.group_number)

        UNION ALL
        SELECT 'teachers.csv: нет строки в users.csv для ' || t.user_email
        FROM demo_teachers t
        WHERE t.user_email IS NOT NULL
          AND NOT EXISTS (SELECT FROM demo_users u WHERE u.email = t.user_email)

        UNION ALL
        SELECT 'teachers.csv: у связанного аккаунта нет роли teacher ' || t.user_email
        FROM demo_teachers t
        WHERE t.user_email IS NOT NULL
          AND NOT EXISTS (SELECT FROM demo_user_roles r
                          WHERE r.email = t.user_email AND r.role_code = 'teacher')

        UNION ALL
        SELECT 'user_roles.csv: нет строки в users.csv для ' || r.email
        FROM demo_user_roles r
        WHERE NOT EXISTS (SELECT FROM demo_users u WHERE u.email = r.email)

        UNION ALL
        -- Роль admin назначает только технический скрипт db/admin.sql.
        SELECT 'user_roles.csv: роль ' || r.role_code || ' нельзя назначить из CSV'
        FROM demo_user_roles r
        WHERE r.role_code NOT IN ('teacher', 'shop')

        UNION ALL
        SELECT 'products.csv: повторяется название ' || p.name
        FROM demo_products p
        GROUP BY p.name
        HAVING count(*) > 1
    ) checks(problem);

    IF problems IS NOT NULL THEN
        RAISE EXCEPTION 'CSV-файлы демо-набора не согласованы:%', E'\n' || problems
            USING ERRCODE = '22023';
    END IF;
END $$;


-- =====================================================================
-- 2. Справочники в порядке внешних ключей
-- =====================================================================
-- Естественные ключи из CSV превращаются в сгенерированные id через JOIN.

-- Загрузку выполняет не пользователь приложения.
SELECT set_config('app.user_id', '', true);

INSERT INTO faculties (name, mai_code)
SELECT name, mai_code
FROM demo_faculties;

INSERT INTO subjects (name)
SELECT name
FROM demo_subjects;

INSERT INTO groups (number, course, faculty_id)
SELECT g.number, g.course, f.id
FROM demo_groups g
JOIN faculties f ON f.mai_code = g.faculty_code;

-- Аккаунты созданы за 30–89 дней до сегодняшнего дня (сдвиг зависит от почты).
-- Преподаватель, который ещё не входил, пока не дал согласие.
INSERT INTO users (email, password_hash, full_name, must_change_password,
                   created_at, consent_at, consent_version)
SELECT u.email,
       current_setting('demo.hash'),
       u.full_name,
       u.must_change_password,
       joined.moment,
       CASE WHEN NOT u.must_change_password THEN joined.moment END,
       CASE WHEN NOT u.must_change_password THEN 'v1' END
FROM demo_users u
CROSS JOIN LATERAL (
    SELECT now() - make_interval(days => 30 + (abs(hashtext(u.email)::bigint) % 60)::integer) AS moment
) joined;

INSERT INTO students (id, group_id)
SELECT u.id, g.id
FROM demo_students s
JOIN users u ON u.email = s.email
JOIN groups g ON g.number = s.group_number;

-- Нулевой баланс создаётся вместе со студентом (как это делает сервис Go).
INSERT INTO balances (student_id)
SELECT id
FROM students;

-- LEFT JOIN: преподаватель без аккаунта получает user_id = NULL.
INSERT INTO teachers (mai_code, full_name, email, user_id)
SELECT t.mai_code, t.full_name, t.email, u.id
FROM demo_teachers t
LEFT JOIN users u ON u.email = t.user_email;

INSERT INTO user_roles (user_id, role_id, assigned_at)
SELECT u.id, r.id, u.created_at
FROM demo_user_roles ur
JOIN users u ON u.email = ur.email
JOIN roles r ON r.code = ur.role_code;

-- stock в products.csv — остаток до заказов, которые создаются ниже.
INSERT INTO products (name, description, price, stock, on_sale)
SELECT name, coalesce(description, ''), price, stock, on_sale
FROM demo_products;


-- =====================================================================
-- 3. Расписание
-- =====================================================================
-- Недельный шаблон: день недели (1 = понедельник), номер пары, код
-- преподавателя, предмет, вид занятия, аудитория, группы.
-- По нему создаются занятия на две недели до и две недели после сегодня.

CREATE TEMP TABLE demo_timetable (weekday, slot_no, teacher_code, subject, kind, room, group_numbers)
ON COMMIT DROP AS
VALUES
    -- понедельник
    (1, 1, 'demo-t1', 'Базы данных', 'lecture', 'ГУК Б-311', ARRAY['М8О-101Б-26', 'М8О-102Б-26']),
    (1, 2, 'demo-t2', 'Математический анализ', 'practice', '3-414', ARRAY['М8О-101Б-26']),
    (1, 3, 'demo-t2', 'Математический анализ', 'practice', '3-414', ARRAY['М8О-102Б-26']),
    (1, 3, 'demo-t3', 'Алгоритмы и структуры данных', 'lecture', 'ГУК В-215', ARRAY['М8О-207Б-25']),
    (1, 4, 'demo-t3', 'Алгоритмы и структуры данных', 'lab', '24Б-117', ARRAY['М8О-207Б-25']),
    (1, 2, 'demo-t4', 'Теория автоматического управления', 'lecture', 'ГУК А-120', ARRAY['М3О-305Б-24']),
    -- вторник
    (2, 1, 'demo-t1', 'Базы данных', 'practice', '24Б-205', ARRAY['М8О-101Б-26']),
    (2, 2, 'demo-t1', 'Базы данных', 'practice', '24Б-205', ARRAY['М8О-102Б-26']),
    (2, 4, 'demo-t1', 'Базы данных', 'lab', '24Б-117', ARRAY['М8О-207Б-25']),
    (2, 3, 'demo-t6', 'Физика', 'lecture', 'ГУК Б-311', ARRAY['М8О-101Б-26', 'М8О-102Б-26']),
    (2, 2, 'demo-t4', 'Теория автоматического управления', 'practice', '6-301', ARRAY['М3О-305Б-24']),
    (2, 3, 'demo-t5', 'Теория вероятностей и математическая статистика', 'practice', '6-302', ARRAY['М3О-305Б-24']),
    -- среда
    (3, 1, 'demo-t1', 'Базы данных', 'lab', '24Б-117', ARRAY['М8О-101Б-26']),
    (3, 4, 'demo-t1', 'Базы данных', 'lab', '24Б-117', ARRAY['М8О-102Б-26']),
    (3, 2, 'demo-t2', 'Математический анализ', 'lecture', 'ГУК Б-311', ARRAY['М8О-101Б-26', 'М8О-102Б-26']),
    (3, 3, 'demo-t5', 'Теория вероятностей и математическая статистика', 'lecture', 'ГУК В-215', ARRAY['М8О-207Б-25']),
    (3, 4, 'demo-t4', 'Теория автоматического управления', 'lab', '6-305', ARRAY['М3О-305Б-24']),
    -- четверг
    (4, 1, 'demo-t1', 'Базы данных', 'practice', '24Б-205', ARRAY['М8О-101Б-26']),
    (4, 3, 'demo-t6', 'Физика', 'lab', '9-201', ARRAY['М8О-101Б-26']),
    (4, 4, 'demo-t6', 'Физика', 'lab', '9-201', ARRAY['М8О-102Б-26']),
    (4, 1, 'demo-t3', 'Алгоритмы и структуры данных', 'practice', '24Б-210', ARRAY['М8О-207Б-25']),
    (4, 2, 'demo-t5', 'Теория вероятностей и математическая статистика', 'practice', '3-417', ARRAY['М8О-207Б-25']),
    (4, 3, 'demo-t4', 'Теория автоматического управления', 'practice', '6-301', ARRAY['М3О-305Б-24']),
    -- пятница
    (5, 1, 'demo-t1', 'Базы данных', 'lecture', 'ГУК Б-311', ARRAY['М8О-101Б-26', 'М8О-102Б-26']),
    (5, 2, 'demo-t2', 'Математический анализ', 'practice', '3-414', ARRAY['М8О-101Б-26']),
    (5, 3, 'demo-t2', 'Математический анализ', 'practice', '3-414', ARRAY['М8О-102Б-26']),
    (5, 4, 'demo-t3', 'Алгоритмы и структуры данных', 'lab', '24Б-117', ARRAY['М8О-207Б-25']),
    (5, 2, 'demo-t5', 'Теория вероятностей и математическая статистика', 'lecture', 'ГУК А-120', ARRAY['М3О-305Б-24']),
    (5, 5, 'demo-t4', 'Теория автоматического управления', 'lab', '6-305', ARRAY['М3О-305Б-24']),
    -- суббота
    (6, 1, 'demo-t1', 'Базы данных', 'practice', '24Б-205', ARRAY['М8О-101Б-26']),
    (6, 2, 'demo-t1', 'Базы данных', 'practice', '24Б-205', ARRAY['М8О-102Б-26']),
    (6, 3, 'demo-t1', 'Базы данных', 'practice', '24Б-205', ARRAY['М8О-207Б-25']);

-- Шаблон должен ссылаться только на загруженных преподавателей, предметы и группы.
DO $$
DECLARE
    problems text;
BEGIN
    SELECT string_agg(DISTINCT problem, E'\n')
    INTO problems
    FROM (
        SELECT 'расписание: неизвестный преподаватель ' || tt.teacher_code
        FROM demo_timetable tt
        WHERE NOT EXISTS (SELECT FROM teachers t WHERE t.mai_code = tt.teacher_code)

        UNION ALL
        SELECT 'расписание: неизвестный предмет ' || tt.subject
        FROM demo_timetable tt
        WHERE NOT EXISTS (SELECT FROM subjects s WHERE s.name = tt.subject)

        UNION ALL
        -- unnest разворачивает массив групп в отдельные строки
        SELECT 'расписание: неизвестная группа ' || n.number
        FROM demo_timetable tt, unnest(tt.group_numbers) n(number)
        WHERE NOT EXISTS (SELECT FROM groups g WHERE g.number = n.number)
    ) checks(problem);

    IF problems IS NOT NULL THEN
        RAISE EXCEPTION 'Расписание демо-набора не совпадает с CSV-файлами:%', E'\n' || problems
            USING ERRCODE = '22023';
    END IF;
END $$;

-- Занятия: каждый день от «сегодня − 14» до «сегодня + 13», которому
-- в шаблоне соответствует день недели.
INSERT INTO lessons (lesson_date, kind, room, teacher_id, subject_id, slot_no)
SELECT d.day, tt.kind::lesson_kind, tt.room, t.id, s.id, tt.slot_no
FROM generate_series(-14, 13) shift
CROSS JOIN LATERAL (SELECT current_date + shift AS day) d
JOIN demo_timetable tt ON tt.weekday = extract(isodow FROM d.day)
JOIN teachers t ON t.mai_code = tt.teacher_code
JOIN subjects s ON s.name = tt.subject
ORDER BY d.day, tt.slot_no, t.mai_code;

-- Группы занятия. Триггер protect_history разрешает это только
-- в транзакции, которая создала занятие, — это как раз она.
INSERT INTO lesson_groups (lesson_id, group_id)
SELECT l.id, g.id
FROM lessons l
JOIN teachers t ON t.id = l.teacher_id
JOIN demo_timetable tt ON tt.weekday = extract(isodow FROM l.lesson_date)
                      AND tt.slot_no = l.slot_no
                      AND tt.teacher_code = t.mai_code
JOIN groups g ON g.number = ANY (tt.group_numbers);


-- =====================================================================
-- 4. Вспомогательные функции (живут только в этом сеансе, схема pg_temp)
-- =====================================================================

-- demo_roll: «случайное» число 0–99, которое всегда одинаково для одного текста.
CREATE FUNCTION pg_temp.demo_roll(seed text) RETURNS bigint LANGUAGE sql AS $$
    SELECT abs(hashtext(seed)::bigint) % 100
$$;

-- demo_post: провести операцию с баллами так же, как сервис Go:
-- заблокировать баланс, создать операцию, добавить проводку.
-- Баланс обновит триггер ledger_apply. Возвращает id операции.
CREATE FUNCTION pg_temp.demo_post(kind operation_type, student bigint, actor bigint, moment timestamptz,
                                  amount bigint, for_mark bigint DEFAULT NULL, for_order bigint DEFAULT NULL,
                                  compensates bigint DEFAULT NULL)
RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE
    operation bigint;
BEGIN
    PERFORM 1 FROM mai.balances WHERE student_id = student FOR UPDATE;

    INSERT INTO mai.operations (type, student_id, attendance_id, order_id, user_id,
                                idempotency_key, original_operation_id, created_at)
    VALUES (kind, student, for_mark, for_order, actor, gen_random_uuid(), compensates, moment)
    RETURNING id INTO operation;

    INSERT INTO mai.ledger (operation_id, student_id, amount, created_at)
    VALUES (operation, student, amount, moment);

    RETURN operation;
END $$;

-- demo_order: оформить заказ номер n: код выдачи, событие placed,
-- списание цены и остатка. Возвращает id заказа, id покупки и цену.
CREATE FUNCTION pg_temp.demo_order(n integer, student bigint, product integer, moment timestamptz,
                                   OUT order_id bigint, OUT purchase bigint, OUT price integer)
LANGUAGE plpgsql AS $$
DECLARE
    code text;
BEGIN
    -- Код выдачи из 6 символов: берём 6 байт md5 от номера заказа
    -- и превращаем каждый байт в символ разрешённого алфавита.
    SELECT string_agg(substr('ABCDEFGHJKMNPQRSTUVWXYZ23456789', get_byte(h, i) % 31 + 1, 1), '' ORDER BY i)
    INTO code
    FROM (SELECT decode(md5('demo-order-' || n), 'hex') AS h) digest,
         generate_series(0, 5) i;

    SELECT p.price INTO price FROM mai.products p WHERE p.id = product FOR UPDATE;

    PERFORM set_config('app.user_id', student::text, true);

    INSERT INTO mai.orders (pickup_code, purchase_price, student_id, product_id, created_at)
    VALUES (code, price, student, product, moment)
    RETURNING id INTO order_id;

    INSERT INTO mai.order_events (order_id, event_type, revision, user_id, occurred_at)
    VALUES (order_id, 'placed', 1, student, moment);

    purchase := pg_temp.demo_post('order_purchase', student, student, moment, -price, for_order => order_id);

    UPDATE mai.products SET stock = stock - 1 WHERE id = product;
END $$;


-- =====================================================================
-- 5. История посещаемости
-- =====================================================================
-- Ведомости сдают только преподаватели со связанным аккаунтом, которые
-- уже прошли первый вход. Занятия остальных остаются без отметок.
-- Для каждого прошедшего занятия:
--   а) отметки всех студентов групп и начисления присутствующим;
--   б) около 2 % отметок преподаватель исправляет через 2 часа:
--      «был» → «не был» отменяет начисление целиком,
--      «не был» → «был» даёт новое начисление.

DO $$
DECLARE
    rate        constant bigint := (SELECT value::bigint FROM parameters WHERE code = 'points_per_lesson');
    lesson      record;
    mark        record;
    fix         record;
    initial     attendance_status;
    attendance  bigint;
    submitted   timestamptz;
    corrected   timestamptz;
    fixed_marks bigint[];   -- отметки занятия, которые будут исправлены
BEGIN
    FOR lesson IN
        SELECT l.id,
               l.lesson_date,
               l.slot_no,
               t.user_id AS actor,
               (l.lesson_date + ts.ends_at) AT TIME ZONE 'Europe/Moscow' AS ends_at
        FROM lessons l
        JOIN teachers t ON t.id = l.teacher_id
        JOIN users u ON u.id = t.user_id
        JOIN time_slots ts ON ts.slot_no = l.slot_no
        WHERE l.lesson_date < current_date
          AND u.is_active
          AND NOT u.must_change_password
        ORDER BY l.lesson_date, l.slot_no, l.id
    LOOP
        -- Ведомость сдана через 5–24 минуты после конца пары.
        submitted := lesson.ends_at + make_interval(mins => 5 + (lesson.id % 20)::integer);
        corrected := submitted + interval '2 hours';
        fixed_marks := '{}';
        PERFORM set_config('app.user_id', lesson.actor::text, true);

        -- а) Первая отправка ведомости.
        FOR mark IN
            SELECT st.id AS student,
                   st.group_id,
                   -- Привычка студента: около 8 % почти не ходят (35 %),
                   -- 25 % ходят нерегулярно (75 %), остальные — регулярно (93 %).
                   pg_temp.demo_roll(u.email || ':' || lesson.lesson_date || ':' || lesson.slot_no)
                       < CASE
                             WHEN pg_temp.demo_roll(u.email) < 8 THEN 35
                             WHEN pg_temp.demo_roll(u.email) < 33 THEN 75
                             ELSE 93
                         END AS present,
                   -- Около 2 % отметок позже исправляются.
                   pg_temp.demo_roll('fix:' || u.email || ':' || lesson.lesson_date || ':' || lesson.slot_no)
                       < 2 AS fixed
            FROM lesson_groups lg
            JOIN students st ON st.group_id = lg.group_id
            JOIN users u ON u.id = st.id
            WHERE lg.lesson_id = lesson.id
            ORDER BY st.group_id, u.full_name
        LOOP
            -- Если отметку потом исправят, сначала ставим противоположную,
            -- чтобы после исправления получилось итоговое значение present.
            IF mark.present <> mark.fixed THEN
                initial := 'present';
            ELSE
                initial := 'absent';
            END IF;

            INSERT INTO attendances (status, marked_at, lesson_id, group_id, student_id)
            VALUES (initial, submitted, lesson.id, mark.group_id, mark.student)
            RETURNING id INTO attendance;

            IF initial = 'present' THEN
                PERFORM pg_temp.demo_post('attendance_award', mark.student, lesson.actor, submitted, rate,
                                          for_mark => attendance);
            END IF;

            IF mark.fixed THEN
                fixed_marks := fixed_marks || attendance;
            END IF;
        END LOOP;

        UPDATE lessons
        SET attendance_submitted_at = submitted,
            attendance_version = 1
        WHERE id = lesson.id;

        CONTINUE WHEN cardinality(fixed_marks) = 0;

        -- б) Исправленная ведомость. Ревизия растёт один раз на всё исправление.
        FOR fix IN
            SELECT a.id AS attendance,
                   a.student_id AS student,
                   o.id AS award        -- начисление за отметку, NULL если «не был»
            FROM attendances a
            LEFT JOIN operations o ON o.attendance_id = a.id AND o.type = 'attendance_award'
            WHERE a.id = ANY (fixed_marks)
            ORDER BY a.id
        LOOP
            IF fix.award IS NOT NULL THEN
                -- «был» → «не был»: отменяем начисление на полную сумму.
                UPDATE attendances
                SET status = 'absent',
                    marked_at = corrected
                WHERE id = fix.attendance;

                PERFORM pg_temp.demo_post('attendance_reversal', fix.student, lesson.actor, corrected, -rate,
                                          for_mark => fix.attendance, compensates => fix.award);
            ELSE
                -- «не был» → «был»: новое начисление.
                UPDATE attendances
                SET status = 'present',
                    marked_at = corrected
                WHERE id = fix.attendance;

                PERFORM pg_temp.demo_post('attendance_award', fix.student, lesson.actor, corrected, rate,
                                          for_mark => fix.attendance);
            END IF;
        END LOOP;

        UPDATE lessons
        SET attendance_version = attendance_version + 1
        WHERE id = lesson.id;
    END LOOP;
END $$;


-- =====================================================================
-- 6. История магазина
-- =====================================================================
-- 12 заказов во всех состояниях. Покупатель — студент, у которого
-- на момент заказа хватало баллов на цену плюс запас в 2 балла.

DO $$
DECLARE
    scenario record;
    product  record;
    purchase record;
    buyer    bigint;
    staff    bigint;
    placed   timestamptz;
    issued   timestamptz;
    closed   timestamptz;
BEGIN
    FOR scenario IN
        SELECT *
        FROM (VALUES
            -- номер, день относительно сегодня, время заказа, итог
            (1,  -11, time '13:20', 'returned'),
            (2,  -10, time '14:10', 'issued'),
            (3,  -9,  time '12:40', 'cancelled'),
            (4,  -8,  time '15:00', 'issued'),
            (5,  -7,  time '13:30', 'returned'),
            (6,  -6,  time '12:15', 'issued'),
            (7,  -5,  time '14:45', 'cancelled'),
            (8,  -4,  time '13:05', 'issued'),
            (9,  -3,  time '12:30', 'issued'),
            (10, -2,  time '13:40', 'placed'),
            (11, -1,  time '12:20', 'placed'),
            (12, -1,  time '15:10', 'placed')
        ) s(n, day_offset, placed_time, outcome)
        ORDER BY n
    LOOP
        placed := (current_date + scenario.day_offset + scenario.placed_time) AT TIME ZONE 'Europe/Moscow';

        -- Перебираем товары в «случайном» порядке, пока не найдём покупателя.
        buyer := NULL;
        FOR product IN
            SELECT id, price
            FROM products
            WHERE on_sale AND stock >= 5
            ORDER BY md5(name || scenario.n)
        LOOP
            SELECT s.id INTO buyer
            FROM students s
            JOIN users u ON u.id = s.id
            WHERE (SELECT coalesce(sum(l.amount), 0)
                   FROM ledger l
                   WHERE l.student_id = s.id
                     AND l.created_at <= placed) >= product.price + 2
            ORDER BY md5(u.email || scenario.n)
            LIMIT 1;

            EXIT WHEN buyer IS NOT NULL;
        END LOOP;

        IF buyer IS NULL THEN
            RAISE NOTICE 'Демо-заказ % пропущен: ни у кого не хватило баллов', scenario.n;
            CONTINUE;
        END IF;

        SELECT * INTO purchase FROM pg_temp.demo_order(scenario.n, buyer, product.id, placed);

        IF scenario.outcome = 'cancelled' THEN
            -- Студент отменил заказ до выдачи: баллы и остаток возвращаются.
            closed := placed + interval '5 hours';

            INSERT INTO order_events (order_id, event_type, revision, user_id, occurred_at)
            VALUES (purchase.order_id, 'cancelled', 2, buyer, closed);

            PERFORM pg_temp.demo_post('order_cancel', buyer, buyer, closed, purchase.price,
                                      for_order => purchase.order_id, compensates => purchase.purchase);

            UPDATE products SET stock = stock + 1 WHERE id = product.id;

        ELSIF scenario.outcome IN ('issued', 'returned') THEN
            -- Сотрудник не выдаёт собственный заказ, поэтому студент с ролью
            -- shop выдаёт только заказы других студентов.
            SELECT ur.user_id INTO staff
            FROM user_roles ur
            JOIN roles r ON r.id = ur.role_id
            WHERE r.code = 'shop'
              AND ur.user_id <> buyer
            ORDER BY md5(ur.user_id || ':' || scenario.n)
            LIMIT 1;

            -- Выдача на следующий день в 11:30.
            issued := (current_date + scenario.day_offset + 1 + time '11:30') AT TIME ZONE 'Europe/Moscow';
            PERFORM set_config('app.user_id', staff::text, true);

            INSERT INTO order_events (order_id, event_type, revision, user_id, occurred_at)
            VALUES (purchase.order_id, 'issued', 2, staff, issued);

            IF scenario.outcome = 'returned' THEN
                -- Возврат через два дня после выдачи.
                closed := issued + interval '2 days 4 hours';

                INSERT INTO order_events (order_id, event_type, revision, user_id, occurred_at)
                VALUES (purchase.order_id, 'returned', 3, staff, closed);

                PERFORM pg_temp.demo_post('order_refund', buyer, staff, closed, purchase.price,
                                          for_order => purchase.order_id, compensates => purchase.purchase);

                UPDATE products SET stock = stock + 1 WHERE id = product.id;
            END IF;
        END IF;
    END LOOP;
END $$;


-- =====================================================================
-- 7. Задолженность (БП-22)
-- =====================================================================
-- Студент 2 курса и старше без заказов вечером последнего дня с начислением
-- тратит все баллы на товар ровно по цене баланса. Затем преподаватель
-- отменяет начисление за этот день целиком, и баланс становится отрицательным.

DO $$
DECLARE
    debt      record;
    purchase  record;
    corrected timestamptz;
BEGIN
    SELECT s.id AS student,
           a.id AS attendance,
           o.id AS award,
           l.id AS lesson,
           l.lesson_date,
           t.user_id AS actor,
           p.id AS product,
           (SELECT -sum(amount) FROM ledger WHERE operation_id = o.id)::bigint AS reversal
    INTO debt
    FROM students s
    JOIN users u ON u.id = s.id
    JOIN groups g ON g.id = s.group_id
    JOIN attendances a ON a.student_id = s.id AND a.status = 'present'
    JOIN lessons l ON l.id = a.lesson_id
    JOIN teachers t ON t.id = l.teacher_id
    JOIN operations o ON o.attendance_id = a.id AND o.type = 'attendance_award'
    -- товар, цена которого равна всему балансу студента
    JOIN products p ON p.on_sale
                   AND p.stock > 0
                   AND p.price = (SELECT sum(amount) FROM ledger WHERE student_id = s.id)
    WHERE g.course >= 2
      AND NOT EXISTS (SELECT FROM orders WHERE student_id = s.id)
      -- начисление ещё не отменено
      AND NOT EXISTS (SELECT FROM operations c WHERE c.original_operation_id = o.id)
      -- последний день, за который у студента есть операции по посещаемости
      AND l.lesson_date = (SELECT max(l2.lesson_date)
                           FROM operations o2
                           JOIN attendances a2 ON a2.id = o2.attendance_id
                           JOIN lessons l2 ON l2.id = a2.lesson_id
                           WHERE o2.student_id = s.id)
    ORDER BY l.lesson_date DESC, md5(u.email), l.slot_no
    LIMIT 1;

    IF NOT FOUND THEN
        RAISE NOTICE 'Демо-задолженность пропущена: ни один баланс не равен цене товара';
        RETURN;
    END IF;

    -- Покупка в 21:00 на все баллы.
    SELECT * INTO purchase
    FROM pg_temp.demo_order(100, debt.student, debt.product,
                            (debt.lesson_date + time '21:00') AT TIME ZONE 'Europe/Moscow');

    -- Исправление отметки в 22:00 того же дня.
    corrected := (debt.lesson_date + time '22:00') AT TIME ZONE 'Europe/Moscow';
    PERFORM set_config('app.user_id', debt.actor::text, true);

    UPDATE attendances
    SET status = 'absent',
        marked_at = corrected
    WHERE id = debt.attendance;

    PERFORM pg_temp.demo_post('attendance_reversal', debt.student, debt.actor, corrected, debt.reversal,
                              for_mark => debt.attendance, compensates => debt.award);

    UPDATE lessons
    SET attendance_version = attendance_version + 1
    WHERE id = debt.lesson;
END $$;


-- Уборка: сбрасываем пользователя и удаляем временные функции.
SELECT set_config('app.user_id', '', true);
DROP FUNCTION pg_temp.demo_order(integer, bigint, integer, timestamptz);
DROP FUNCTION pg_temp.demo_post(operation_type, bigint, bigint, timestamptz, bigint, bigint, bigint, bigint);
DROP FUNCTION pg_temp.demo_roll(text);

-- Пересчёт материализованной сводки посещаемости (миграция 0009):
-- после загрузки истории она должна видеть новые отметки.
SELECT refresh_attendance_by_group_month();
