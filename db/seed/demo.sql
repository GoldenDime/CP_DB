-- Демо-набор с вымышленными данными для чистой БД. Запуск через psql
-- под mai_migrator после миграций и db/seed/reference.sql.
--
-- Запускать из каталога db/seed: \copy ищет CSV относительно текущего
-- каталога psql.
--   cd db/seed && psql -U mai_migrator -d mai_points -v ON_ERROR_STOP=1 -f demo.sql
--
-- Хеш пароля для входа передаётся переменной demo_hash (его даёт хешер Go),
-- иначе ставится заглушка и войти нельзя. Фото товаров загружает только
-- bsserver init, здесь у товаров остаётся фото по умолчанию.
-- Сервер на Go (bsserver init) выполняет те же шаги без этого файла.

SET search_path = mai;

-- Заглушка, если demo_hash не передан в командной строке.
\if :{?demo_hash}
\else
\set demo_hash 'demo-hash-replace-before-login'
\endif

BEGIN;
SET LOCAL ROLE mai_owner;
SELECT set_config('demo.hash', :'demo_hash', true);

-- Демо-аккаунты используют вымышленные домены, как bsserver init в режиме demo.
UPDATE parameters
SET value = 'student.mai.demo,staff.mai.demo'
WHERE code = 'email_domains';

-- 1. Временные таблицы под CSV.
\ir demo-staging.sql

-- 2. Загрузка CSV клиентским COPY.
\copy demo_faculties  FROM 'demo/faculties.csv'  WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_subjects   FROM 'demo/subjects.csv'   WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_groups     FROM 'demo/groups.csv'     WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_users      FROM 'demo/users.csv'      WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_students   FROM 'demo/students.csv'   WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_teachers   FROM 'demo/teachers.csv'   WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_user_roles FROM 'demo/user_roles.csv' WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
\copy demo_products   FROM 'demo/products.csv'   WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')

-- 3. Проверка, перенос в таблицы схемы и генерация истории.
\ir demo-fixture.sql

COMMIT;

-- Короткий итог загрузки.
SELECT 'demo loaded' AS status,
       (SELECT count(*) FROM mai.students)    AS students,
       (SELECT count(*) FROM mai.lessons)     AS lessons,
       (SELECT count(*) FROM mai.attendances) AS marks,
       (SELECT count(*) FROM mai.operations)  AS operations,
       (SELECT count(*) FROM mai.orders)      AS orders;
