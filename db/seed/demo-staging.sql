-- Промежуточные таблицы для CSV-файлов демо-набора db/seed/demo/.
--
-- Одна временная таблица на файл. Имена столбцов совпадают с заголовком CSV:
-- COPY ... WITH (HEADER MATCH) отклонит файл с переименованным или
-- переставленным столбцом. COPY сам приводит типы и называет строку файла
-- с неверным значением.
-- Числовых id в файлах нет: строки ссылаются друг на друга по естественным
-- ключам (почта, номер группы, код института, код роли).
-- ON COMMIT DROP: таблицы удаляются в конце транзакции загрузки.

-- faculties.csv — институты
CREATE TEMP TABLE demo_faculties (
    name     text NOT NULL,
    mai_code text NOT NULL
) ON COMMIT DROP;

-- subjects.csv — предметы
CREATE TEMP TABLE demo_subjects (
    name text NOT NULL
) ON COMMIT DROP;

-- groups.csv — группы; faculty_code ссылается на faculties.csv
CREATE TEMP TABLE demo_groups (
    number       text     NOT NULL,
    course       smallint NOT NULL,
    faculty_code text     NOT NULL
) ON COMMIT DROP;

-- users.csv — аккаунты; true в must_change_password — преподаватель до первого входа
CREATE TEMP TABLE demo_users (
    email                text    NOT NULL,
    full_name            text    NOT NULL,
    must_change_password boolean NOT NULL
) ON COMMIT DROP;

-- students.csv — кто из аккаунтов студент и в какой группе
CREATE TEMP TABLE demo_students (
    email        text NOT NULL,
    group_number text NOT NULL
) ON COMMIT DROP;

-- teachers.csv — преподаватели из расписания.
-- email — контакт из расписания, user_email — аккаунт, который связал
-- администратор. Пустой user_email — преподаватель без аккаунта.
CREATE TEMP TABLE demo_teachers (
    mai_code   text NOT NULL,
    full_name  text NOT NULL,
    email      text,
    user_email text
) ON COMMIT DROP;

-- user_roles.csv — роли сотрудников (только teacher и shop)
CREATE TEMP TABLE demo_user_roles (
    email     text NOT NULL,
    role_code text NOT NULL
) ON COMMIT DROP;

-- products.csv — товары. photo_file — файл в db/seed/demo/photos/,
-- его загружает в объектное хранилище bsserver init.
CREATE TEMP TABLE demo_products (
    name        text    NOT NULL,
    description text,
    price       integer NOT NULL,
    stock       integer NOT NULL,
    on_sale     boolean NOT NULL,
    photo_file  text
) ON COMMIT DROP;
