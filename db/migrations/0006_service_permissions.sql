-- +goose Up
-- Миграция 0006. Права служебных операций и запись об установке.

SET search_path = mai, pg_catalog;

-- SELECT ... FOR UPDATE требует права UPDATE. Само изменение заказа
-- всё равно запрещено триггером immutable.
GRANT UPDATE (id) ON orders TO mai_app;

-- Импорт расписания добавляет пары и уточняет их время.
GRANT INSERT, UPDATE (starts_at, ends_at) ON time_slots TO mai_app;

-- Установщик один раз записывает, какой набор данных загружен.
-- Повторные запуски сервера данные не трогают.
CREATE TABLE installation (
    singleton    boolean     PRIMARY KEY DEFAULT true CHECK (singleton),  -- в таблице всегда одна строка
    dataset      text        NOT NULL CHECK (dataset IN ('empty','demo')),
    installed_at timestamptz NOT NULL DEFAULT now()
);

-- Таблицу версий goose создаёт только сам goose. При установке через psql
-- её нет, поэтому право выдаётся по условию.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('mai.goose_db_version') IS NOT NULL THEN
        GRANT SELECT ON goose_db_version TO mai_app;
    END IF;
END $$;
-- +goose StatementEnd
