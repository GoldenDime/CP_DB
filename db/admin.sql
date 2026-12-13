-- Техническое назначение роли admin существующему аккаунту.
--
-- Запускает оператор под личным логином из группы mai_admin:
--   psql -U operator_login -d mai_points -v user_id=42 -f db/admin.sql
--
-- Аккаунт должен быть активен и уже пройти регистрацию: сменить временный
-- пароль и принять согласие. Иначе запрос не найдёт строку и скрипт
-- остановится с ошибкой. Повторный запуск ничего не меняет.
-- Роли teacher и shop назначаются через HTTP API, не этим скриптом.

\set ON_ERROR_STOP on

BEGIN;

-- Проверяем аккаунт. \gset сохраняет id в переменную psql bootstrap_id;
-- если строки нет, psql сообщает об ошибке и прерывает скрипт.
SELECT id
FROM mai.users
WHERE id = :'user_id'::bigint
  AND is_active
  AND NOT must_change_password
  AND consent_at IS NOT NULL
\gset bootstrap_

-- Причина попадёт в журнал изменений вместе с логином оператора.
SELECT set_config('app.reason', 'bootstrap_admin', true);

INSERT INTO mai.user_roles (user_id, role_id)
SELECT :bootstrap_id, id
FROM mai.roles
WHERE code = 'admin'
ON CONFLICT DO NOTHING;

COMMIT;
