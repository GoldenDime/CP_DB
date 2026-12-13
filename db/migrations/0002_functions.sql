-- +goose Up
-- Миграция 0002. Технические функции и триггеры.
--
-- Четыре функции защищают данные независимо от того, кто пишет в БД:
--   deny_modification — запрещает UPDATE/DELETE неизменяемой истории;
--   protect_history   — не даёт менять «паспорт» занятия и отметки;
--   ledger_apply      — прибавляет проводку к балансу студента;
--   audit_row         — пишет каждое изменение в audit_log.
-- Бизнес-проверок (права, суммы, сроки) здесь нет, их делает сервер на Go.
-- Ошибка 55000 (object_not_in_prerequisite_state) означает «историю менять нельзя».

SET search_path = mai, pg_catalog;


-- =====================================================================
-- deny_modification: таблица только на добавление
-- =====================================================================

-- +goose StatementBegin
CREATE FUNCTION deny_modification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'history is immutable' USING ERRCODE = '55000';
END $$;
-- +goose StatementEnd


-- =====================================================================
-- protect_history: что можно менять в занятии и отметке
-- =====================================================================
-- Аргументы триггера (TG_ARGV) — список столбцов, которые менять можно.
-- Остальные столбцы строки должны остаться прежними.

-- +goose StatementBegin
CREATE FUNCTION protect_history() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    mutable_columns text[] := TG_ARGV;  -- разрешённые для изменения столбцы
BEGIN
    -- Группы занятия добавляются только в транзакции, которая создала занятие.
    IF TG_TABLE_NAME = 'lesson_groups' AND TG_OP = 'INSERT' THEN
        IF NOT EXISTS (
            SELECT 1
            FROM lessons
            WHERE id = NEW.lesson_id
              AND creation_xid = pg_current_xact_id()
        ) THEN
            RAISE EXCEPTION 'lesson groups are fixed by the creating transaction'
                USING ERRCODE = '55000';
        END IF;
        RETURN NEW;
    END IF;

    -- Удалять нельзя. При обновлении сравниваем строки целиком без
    -- разрешённых столбцов: оператор jsonb «-» убирает эти ключи.
    IF TG_OP = 'DELETE' OR
       (to_jsonb(OLD) - mutable_columns) IS DISTINCT FROM (to_jsonb(NEW) - mutable_columns) THEN
        RAISE EXCEPTION 'historical identity is immutable' USING ERRCODE = '55000';
    END IF;

    -- Время первой отправки ведомости, однажды записанное, не меняется.
    IF TG_TABLE_NAME = 'lessons' THEN
        IF OLD.attendance_submitted_at IS NOT NULL
           AND OLD.attendance_submitted_at IS DISTINCT FROM NEW.attendance_submitted_at THEN
            RAISE EXCEPTION 'first submission time is immutable' USING ERRCODE = '55000';
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd


-- =====================================================================
-- ledger_apply: проводка меняет баланс
-- =====================================================================
-- Сервер на Go сначала блокирует строку balances (SELECT ... FOR UPDATE),
-- потом вставляет проводку. Триггер прибавляет сумму к балансу в той же
-- транзакции, поэтому баланс всегда равен сумме ledger.
-- SECURITY DEFINER: функция работает с правами владельца схемы, чтобы
-- обновить balances, даже если у вызывающего нет такого права.

-- +goose StatementBegin
CREATE FUNCTION ledger_apply() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = mai, pg_temp AS $$
BEGIN
    -- Проводки пишутся только вместе с операцией, в её транзакции.
    IF NOT EXISTS (
        SELECT 1
        FROM operations
        WHERE id = NEW.operation_id
          AND creation_xid = pg_current_xact_id()
    ) THEN
        RAISE EXCEPTION 'entries belong to the operation creating transaction'
            USING ERRCODE = '55000';
    END IF;

    UPDATE balances
    SET value = value + NEW.amount,
        updated_at = clock_timestamp()
    WHERE student_id = NEW.student_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'ledger requires an existing balance'
            USING ERRCODE = '23503', CONSTRAINT = 'ledger_balance_required';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd


-- =====================================================================
-- audit_row: журнал изменений
-- =====================================================================
-- Аргументы триггера — имена столбцов ключа строки (например, 'id').
-- Сервер передаёт в транзакции:
--   app.user_id — кто из пользователей приложения выполнил действие;
--   app.reason  — причина исправления (без ФИО и почты).
-- В журнал не попадают ФИО, почта, хеш пароля и creation_xid.
-- В новое значение добавляются служебные ключи _changed_fields и _reason.

-- +goose StatementBegin
CREATE FUNCTION audit_row() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = mai, pg_temp AS $$
DECLARE
    old_data       jsonb;
    new_data       jsonb;
    changed_fields jsonb;
    row_key        text := '';
    key_name       text;
    actor          bigint := nullif(current_setting('app.user_id', true), '')::bigint;
    reason         text   := nullif(current_setting('app.reason', true), '');
BEGIN
    IF TG_OP <> 'INSERT' THEN
        old_data := to_jsonb(OLD);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        new_data := to_jsonb(NEW);
    END IF;

    -- Обновление без изменений не пишем.
    IF TG_OP = 'UPDATE' AND old_data = new_data THEN
        RETURN NULL;
    END IF;

    -- Отметка о сверке баланса (только checked_at) — не исправление баланса.
    IF TG_TABLE_NAME = 'balances' AND TG_OP = 'UPDATE'
       AND (old_data - 'checked_at') = (new_data - 'checked_at') THEN
        RETURN NULL;
    END IF;

    -- Список изменённых полей по алфавиту.
    SELECT jsonb_agg(field ORDER BY field)
    INTO changed_fields
    FROM (
        SELECT jsonb_object_keys(coalesce(old_data, '{}'::jsonb) || coalesce(new_data, '{}'::jsonb)) AS field
    ) fields
    WHERE (old_data -> field) IS DISTINCT FROM (new_data -> field);

    -- Ключ строки: значения ключевых столбцов через двоеточие.
    FOREACH key_name IN ARRAY TG_ARGV LOOP
        IF row_key <> '' THEN
            row_key := row_key || ':';
        END IF;
        row_key := row_key || (coalesce(new_data, old_data) ->> key_name);
    END LOOP;

    -- Убираем персональные данные и технические номера транзакций.
    old_data := old_data - ARRAY['full_name', 'email', 'password_hash', 'creation_xid'];
    new_data := new_data - ARRAY['full_name', 'email', 'password_hash', 'creation_xid'];

    -- Служебные поля кладём в новое значение, а для DELETE — в старое.
    IF new_data IS NOT NULL THEN
        new_data := new_data || jsonb_build_object('_changed_fields', changed_fields);
        IF reason IS NOT NULL THEN
            new_data := new_data || jsonb_build_object('_reason', reason);
        END IF;
    ELSE
        old_data := old_data || jsonb_build_object('_changed_fields', changed_fields);
        IF reason IS NOT NULL THEN
            old_data := old_data || jsonb_build_object('_reason', reason);
        END IF;
    END IF;

    INSERT INTO audit_log (table_name, record_id, old_value, new_value, user_id, db_user)
    VALUES (TG_TABLE_NAME, row_key, old_data, new_data, actor, session_user);
    RETURN NULL;
END $$;
-- +goose StatementEnd


-- =====================================================================
-- Триггеры
-- =====================================================================

-- Баланс меняется только через проводку.
CREATE TRIGGER ledger_balance AFTER INSERT ON ledger
    FOR EACH ROW EXECUTE FUNCTION ledger_apply();

-- У отметки можно менять только статус и время отметки.
CREATE TRIGGER attendance_identity BEFORE UPDATE OR DELETE ON attendances
    FOR EACH ROW EXECUTE FUNCTION protect_history('status', 'marked_at');

-- У занятия можно менять только время отправки и ревизию ведомости.
CREATE TRIGGER lesson_history BEFORE UPDATE OR DELETE ON lessons
    FOR EACH ROW EXECUTE FUNCTION protect_history('attendance_submitted_at', 'attendance_version');

-- Состав групп занятия задаётся один раз.
CREATE TRIGGER lesson_groups_history BEFORE INSERT OR UPDATE OR DELETE ON lesson_groups
    FOR EACH ROW EXECUTE FUNCTION protect_history();

-- Неизменяемая история: журнал, операции, проводки, заказы и их события.
CREATE TRIGGER immutable BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION deny_modification();
CREATE TRIGGER immutable BEFORE UPDATE OR DELETE ON operations
    FOR EACH ROW EXECUTE FUNCTION deny_modification();
CREATE TRIGGER immutable BEFORE UPDATE OR DELETE ON ledger
    FOR EACH ROW EXECUTE FUNCTION deny_modification();
CREATE TRIGGER immutable BEFORE UPDATE OR DELETE ON orders
    FOR EACH ROW EXECUTE FUNCTION deny_modification();
CREATE TRIGGER immutable BEFORE UPDATE OR DELETE ON order_events
    FOR EACH ROW EXECUTE FUNCTION deny_modification();

-- Аудит таблиц с ключом id.
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON users
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON roles
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON faculties
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON groups
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON students
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON teachers
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON subjects
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON lessons
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON attendances
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON products
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON orders
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON order_events
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON operations
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON ledger
    FOR EACH ROW EXECUTE FUNCTION audit_row('id');

-- Аудит таблиц с другим или составным ключом.
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON parameters
    FOR EACH ROW EXECUTE FUNCTION audit_row('code');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON user_roles
    FOR EACH ROW EXECUTE FUNCTION audit_row('user_id', 'role_id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON balances
    FOR EACH ROW EXECUTE FUNCTION audit_row('student_id');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON time_slots
    FOR EACH ROW EXECUTE FUNCTION audit_row('slot_no');
CREATE TRIGGER audit AFTER INSERT OR UPDATE OR DELETE ON lesson_groups
    FOR EACH ROW EXECUTE FUNCTION audit_row('lesson_id', 'group_id');
