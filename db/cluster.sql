-- Начальная настройка кластера PostgreSQL: роли, база mai_points, схема mai.
--
-- Это не миграция: роли общие для всего кластера, поэтому скрипт запускает
-- суперпользователь до миграций. Скрипт можно запускать повторно: каждый
-- объект создаётся, только если его ещё нет.
--
--   psql -U postgres -v ON_ERROR_STOP=1 -f db/cluster.sql
--
-- Пароли берутся из переменных окружения и в репозиторий не попадают:
--   APP_PASS      — mai_app (сервер на Go);
--   MIGRATOR_PASS — mai_migrator (миграции и сиды);
--   REPORT_PASS   — mai_report (отчёты);
--   OPERATOR_PASS — local_operator (личный логин оператора стенда).
-- Без переменной пароль не меняется, а local_operator не создаётся.
-- Так скрипт запускают тесты: там вход без пароля (trust).

\set ON_ERROR_STOP on


-- =====================================================================
-- Роли
-- =====================================================================
-- \gexec выполняет текст, который вернул запрос. Если роль уже есть,
-- запрос вернёт ноль строк и ничего не выполнится.

-- Владелец всех объектов схемы. Войти под ним нельзя.
SELECT 'CREATE ROLE mai_owner NOLOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mai_owner') \gexec

-- Группа технических администраторов БД. Каждому человеку — свой логин в ней.
SELECT 'CREATE ROLE mai_admin NOLOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mai_admin') \gexec

-- Чтение представлений-метрик.
SELECT 'CREATE ROLE mai_report LOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mai_report') \gexec

-- Сервер на Go.
SELECT 'CREATE ROLE mai_app LOGIN'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mai_app') \gexec

-- Применяет миграции и сиды от имени mai_owner.
SELECT 'CREATE ROLE mai_migrator LOGIN IN ROLE mai_owner'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'mai_migrator') \gexec


-- =====================================================================
-- Пароли из окружения
-- =====================================================================
-- \getenv не меняет переменную psql, если переменной окружения нет,
-- а :{?имя} проверяет, задана ли переменная psql.

\getenv app_pass APP_PASS
\getenv migrator_pass MIGRATOR_PASS
\getenv operator_pass OPERATOR_PASS
\getenv report_pass REPORT_PASS

\if :{?report_pass}
ALTER ROLE mai_report LOGIN PASSWORD :'report_pass';
\endif
\if :{?app_pass}
ALTER ROLE mai_app PASSWORD :'app_pass';
\endif
\if :{?migrator_pass}
ALTER ROLE mai_migrator PASSWORD :'migrator_pass';
\endif
\if :{?operator_pass}
-- Личный логин оператора учебного стенда. Новый логин создаётся так же:
--   CREATE ROLE admin_ivanov LOGIN IN ROLE mai_admin;
SELECT 'CREATE ROLE local_operator LOGIN IN ROLE mai_admin'
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'local_operator') \gexec
ALTER ROLE local_operator PASSWORD :'operator_pass';
\endif


-- =====================================================================
-- База данных
-- =====================================================================
-- Русская сортировка строк через ICU. CREATE DATABASE нельзя выполнить
-- внутри транзакции или DO-блока, поэтому снова \gexec.

SELECT $$
    CREATE DATABASE mai_points
        OWNER mai_owner
        ENCODING 'UTF8'
        LOCALE_PROVIDER icu
        ICU_LOCALE 'ru-RU'
        TEMPLATE template0
$$
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'mai_points') \gexec

\connect mai_points

BEGIN;
-- Подключаться могут только роли проекта.
REVOKE ALL ON DATABASE mai_points FROM PUBLIC;
GRANT CONNECT ON DATABASE mai_points TO mai_migrator, mai_app, mai_admin, mai_report;

-- Время по Москве и схема mai по умолчанию для всех подключений.
ALTER DATABASE mai_points SET timezone = 'Europe/Moscow';
ALTER DATABASE mai_points SET search_path = mai;

-- В схеме public никто ничего не создаёт.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA IF NOT EXISTS mai AUTHORIZATION mai_owner;
COMMIT;
