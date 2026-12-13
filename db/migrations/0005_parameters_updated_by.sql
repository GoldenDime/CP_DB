-- +goose Up
-- Миграция 0005. Кто и когда последним изменил параметр (П-1…П-4).
-- updated_by пустой (NULL), если значение записал справочный seed или технический SQL.

SET search_path = mai, pg_catalog;

ALTER TABLE parameters
    ADD COLUMN updated_by bigint REFERENCES users (id),
    ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

COMMENT ON COLUMN parameters.updated_by IS 'Администратор, изменивший значение через /api/v1/admin/parameters; NULL для seed';
COMMENT ON COLUMN parameters.updated_at IS 'Время последнего изменения';
