-- +goose Up
SET search_path = mai, pg_catalog;

-- Движение и изменение баланса фиксируются или откатываются вместе.
-- +goose StatementBegin
CREATE FUNCTION ledger_apply() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = mai, pg_temp AS $$
BEGIN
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

-- Автор и причина изменения передаются из Go на время транзакции.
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

    -- Убираем персональные данные и хеш пароля.
    old_data := old_data - ARRAY['full_name', 'email', 'password_hash'];
    new_data := new_data - ARRAY['full_name', 'email', 'password_hash'];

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

    INSERT INTO audit_log (table_name, record_id, action, old_value, new_value, user_id, db_user)
    VALUES (TG_TABLE_NAME, row_key, TG_OP, old_data, new_data, actor, session_user);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- =====================================================================
-- Триггеры
-- =====================================================================

-- Баланс меняется только через проводку.
CREATE TRIGGER ledger_balance AFTER INSERT ON ledger
    FOR EACH ROW EXECUTE FUNCTION ledger_apply();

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
