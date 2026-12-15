-- +goose Up
-- Миграция 0001. Типы и таблицы схемы mai.
--
-- Схема ставится в чистую БД под ролью mai_owner (подробнее в db/README.md).
-- Здесь только структура данных: ключи, ограничения CHECK/UNIQUE/FK и индексы.
-- Бизнес-правила (права, суммы, окна времени) проверяет сервер на Go.
--
-- Порядок столбцов и ограничений не менять: от него зависят имена
-- автоматических ограничений (например, users_check1) и содержимое аудита.

SET search_path = mai, pg_catalog;


-- =====================================================================
-- Перечисления
-- =====================================================================

-- Вид занятия: лекция, практика, лабораторная.
CREATE TYPE lesson_kind AS ENUM ('lecture', 'practice', 'lab');

-- Отметка посещения. Опоздавший считается присутствовавшим.
CREATE TYPE attendance_status AS ENUM ('present', 'absent');

-- События заказа: оформлен, выдан, отменён, возвращён.
CREATE TYPE order_event_type AS ENUM ('placed', 'issued', 'cancelled', 'returned');

-- Типы операций с баллами: начисление и отмена начисления за посещение,
-- покупка, отмена заказа до выдачи и возврат после выдачи.
CREATE TYPE operation_type AS ENUM (
    'attendance_award',
    'attendance_reversal',
    'order_purchase',
    'order_cancel',
    'order_refund'
);


-- =====================================================================
-- Пользователи и роли
-- =====================================================================

CREATE TABLE users (
    id                   bigint       GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email                varchar(255) NOT NULL UNIQUE,
    password_hash        varchar(255) NOT NULL,
    full_name            varchar(150) NOT NULL,
    is_active            boolean      NOT NULL DEFAULT true,
    created_at           timestamptz  NOT NULL DEFAULT now(),
    must_change_password boolean      NOT NULL DEFAULT false,  -- преподаватель до первого входа
    consent_at           timestamptz,                          -- когда дано согласие на обработку данных
    consent_version      varchar(20),                          -- какая версия текста согласия принята
    -- почта в нижнем регистре и похожа на адрес
    CHECK (email = lower(email) AND email ~ '^[^@\s]+@[a-z0-9.-]+$'),
    CHECK (char_length(full_name) BETWEEN 2 AND 150),
    CHECK (full_name ~ '^[А-Яа-яЁёA-Za-z -]+$'),
    CHECK (btrim(password_hash) <> ''),
    -- время и версия согласия заполняются только вместе
    CHECK ((consent_at IS NULL) = (consent_version IS NULL)),
    CHECK (consent_version IS NULL OR btrim(consent_version) <> ''),
    -- без согласия может быть только тот, кто ещё не сменил временный пароль
    CHECK (must_change_password OR consent_at IS NOT NULL)
);

-- Роли сотрудников. Студент определяется записью в students, а не ролью.
CREATE TABLE roles (
    id   smallint     GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code varchar(20)  NOT NULL UNIQUE CHECK (code IN ('teacher', 'shop', 'admin')),
    name varchar(100) NOT NULL
);

CREATE TABLE user_roles (
    user_id     bigint      NOT NULL REFERENCES users ON DELETE RESTRICT,
    role_id     smallint    NOT NULL REFERENCES roles ON DELETE RESTRICT,
    assigned_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, role_id)
);
CREATE INDEX user_roles_role_idx ON user_roles(role_id);


-- =====================================================================
-- Параметры системы (П-1…П-4)
-- =====================================================================

-- Значение хранится строкой, формат проверяется отдельно для каждого кода.
CREATE TABLE parameters (
    code       varchar(50)  PRIMARY KEY,
    value      varchar(255) NOT NULL,
    updated_by bigint       REFERENCES users(id),
    updated_at timestamptz  NOT NULL DEFAULT now(),
    CHECK (CASE code
        WHEN 'points_per_lesson'   THEN value ~ '^[1-9][0-9]{0,3}$'           -- П-1: баллы за пару, 1–9999
        WHEN 'email_domains'       THEN value ~ '^[a-z0-9.-]+(,[a-z0-9.-]+)*$' -- П-2: домены через запятую
        WHEN 'return_days'         THEN value ~ '^[0-9]{1,3}$'                -- П-3: дней на возврат
        WHEN 'code_window_minutes' THEN value ~ '^([1-9]|[1-5][0-9]|60)$'     -- П-4: срок кода, 1–60 минут
        ELSE false                                                            -- неизвестный код запрещён
    END)
);
COMMENT ON COLUMN parameters.updated_by IS 'Администратор, изменивший значение через /api/v1/admin/parameters; NULL для seed';
COMMENT ON COLUMN parameters.updated_at IS 'Время последнего изменения';


-- =====================================================================
-- Журнал изменений (заполняется триггером audit_row из миграции 0002)
-- =====================================================================

CREATE TABLE audit_log (
    id         bigint       GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    table_name varchar(63)  NOT NULL,
    record_id  varchar(100) NOT NULL,          -- ключ строки, составной ключ через двоеточие
    old_value  jsonb,                          -- строка до изменения (NULL для INSERT)
    new_value  jsonb,                          -- строка после изменения (NULL для DELETE)
    changed_at timestamptz  NOT NULL DEFAULT clock_timestamp(),
    user_id    bigint       REFERENCES users ON DELETE RESTRICT,  -- пользователь приложения
    db_user    name         NOT NULL DEFAULT session_user,        -- логин подключения к БД
    action     varchar(6)   NOT NULL,
    CONSTRAINT audit_log_action_values_check CHECK (
        (action = 'INSERT' AND old_value IS NULL AND new_value IS NOT NULL)
        OR (action = 'UPDATE' AND old_value IS NOT NULL AND new_value IS NOT NULL)
        OR (action = 'DELETE' AND old_value IS NOT NULL AND new_value IS NULL)
    )
);
COMMENT ON COLUMN audit_log.action IS 'Тип операции: INSERT, UPDATE или DELETE (TG_OP триггера)';

-- Фильтр журнала по таблице и типу операции в /api/v1/admin/audit.
CREATE INDEX audit_log_table_action_idx ON audit_log (table_name, action);
CREATE INDEX audit_log_record_idx  ON audit_log(table_name, record_id, changed_at);
-- BRIN-индекс компактен и подходит для столбца, который растёт вместе с таблицей
CREATE INDEX audit_log_changed_idx ON audit_log USING brin(changed_at);


-- =====================================================================
-- Институты, группы, студенты, балансы
-- =====================================================================

CREATE TABLE faculties (
    id       integer      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name     varchar(255) NOT NULL UNIQUE,
    mai_code varchar(50)  UNIQUE                -- код в расписании МАИ
);

CREATE TABLE groups (
    id         integer     GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    number     varchar(30) NOT NULL UNIQUE,     -- например, М8О-101Б-26
    course     smallint    NOT NULL CHECK (course BETWEEN 1 AND 6),
    faculty_id integer     NOT NULL REFERENCES faculties ON DELETE RESTRICT
);
CREATE INDEX groups_faculty_course_idx ON groups(faculty_id, course);

-- Студент — это пользователь с записью здесь. id совпадает с users.id.
CREATE TABLE students (
    id       bigint  PRIMARY KEY REFERENCES users ON DELETE RESTRICT,
    group_id integer NOT NULL REFERENCES groups ON DELETE RESTRICT
);
CREATE INDEX students_group_idx ON students(group_id);

-- Текущий баланс студента — проекция суммы ledger.
-- Может быть отрицательным после отмены начисления (БП-22).
CREATE TABLE balances (
    student_id bigint      PRIMARY KEY REFERENCES students ON DELETE RESTRICT,
    value      bigint      NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz                        -- время последней успешной сверки с ledger
);


-- =====================================================================
-- Расписание: преподаватели, предметы, пары, занятия
-- =====================================================================

-- Преподаватель из расписания. user_id заполняет администратор,
-- когда связывает запись расписания с аккаунтом.
CREATE TABLE teachers (
    id        integer      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    full_name varchar(255) NOT NULL,
    email     varchar(255),
    mai_code  varchar(50)  UNIQUE,               -- GUID преподавателя в расписании МАИ
    user_id   bigint       UNIQUE REFERENCES users ON DELETE RESTRICT,
    CHECK (email = lower(email))
);

CREATE TABLE subjects (
    id   integer      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name varchar(255) NOT NULL UNIQUE
);

-- Сетка пар: номер пары и её время.
CREATE TABLE time_slots (
    slot_no   smallint PRIMARY KEY CHECK (slot_no BETWEEN 1 AND 10),
    starts_at time     NOT NULL UNIQUE,
    ends_at   time     NOT NULL,
    CHECK (ends_at > starts_at)
);

CREATE TABLE lessons (
    id                      bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    lesson_date             date        NOT NULL,
    kind                    lesson_kind NOT NULL,
    room                    varchar(30),
    mai_code                varchar(50) UNIQUE,
    teacher_id              integer     NOT NULL REFERENCES teachers ON DELETE RESTRICT,
    subject_id              integer     NOT NULL REFERENCES subjects ON DELETE RESTRICT,
    slot_no                 smallint    NOT NULL REFERENCES time_slots ON DELETE RESTRICT,
    attendance_submitted_at timestamptz,          -- время первой отправки ведомости
    attendance_version      bigint      NOT NULL DEFAULT 0 CHECK (attendance_version >= 0),  -- ревизия ведомости
        -- у преподавателя одна пара в один слот одного дня
    UNIQUE (teacher_id, lesson_date, slot_no)
);
CREATE INDEX lessons_date_idx    ON lessons(lesson_date);
CREATE INDEX lessons_subject_idx ON lessons(subject_id);

-- Какие группы были на занятии (поток из нескольких групп — несколько строк).
CREATE TABLE lesson_groups (
    lesson_id bigint  NOT NULL REFERENCES lessons ON DELETE CASCADE,
    group_id  integer NOT NULL REFERENCES groups ON DELETE RESTRICT,
    PRIMARY KEY (lesson_id, group_id)
);
CREATE INDEX lesson_groups_group_idx ON lesson_groups(group_id, lesson_id);

-- Отметка посещения. group_id хранит группу студента на момент занятия,
-- поэтому перевод в другую группу не меняет старые отметки.
CREATE TABLE attendances (
    id         bigint            GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status     attendance_status NOT NULL,
    marked_at  timestamptz       NOT NULL DEFAULT clock_timestamp(),
    lesson_id  bigint            NOT NULL,
    group_id   integer           NOT NULL,
    student_id bigint            NOT NULL REFERENCES students ON DELETE RESTRICT,
    -- группа должна быть среди групп этого занятия
    FOREIGN KEY (lesson_id, group_id) REFERENCES lesson_groups ON DELETE RESTRICT,
    -- одна отметка на студента на занятие (БП-8)
    UNIQUE (lesson_id, student_id)
);
CREATE INDEX attendances_student_idx ON attendances(student_id);


-- =====================================================================
-- Магазин: товары, заказы, события заказа
-- =====================================================================

CREATE TABLE products (
    id          integer       GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        varchar(100)  NOT NULL CHECK (btrim(name) <> ''),
    description varchar(2000) NOT NULL DEFAULT '',
    photo_path  varchar(255)  NOT NULL DEFAULT 'no-photo.png',  -- ключ объекта в S3/MinIO
    price       integer       NOT NULL CHECK (price > 0),
    stock       integer       NOT NULL CHECK (stock >= 0),      -- остаток не бывает отрицательным
    on_sale     boolean       NOT NULL DEFAULT true
);

-- Заказ неизменяем. Статус заказа — последнее событие в order_events.
CREATE TABLE orders (
    id             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- код выдачи: 6 символов без похожих букв и цифр (нет I, L, O, 0, 1)
    pickup_code    char(6)     NOT NULL UNIQUE CHECK (pickup_code ~ '^[A-HJKMNP-Z2-9]{6}$'),
    purchase_price integer     NOT NULL CHECK (purchase_price > 0),  -- цена на момент покупки
    created_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    student_id     bigint      NOT NULL REFERENCES students ON DELETE RESTRICT,
    product_id     integer     NOT NULL REFERENCES products ON DELETE RESTRICT
);
CREATE INDEX orders_student_idx ON orders(student_id, created_at DESC, id DESC);
CREATE INDEX orders_product_idx ON orders(product_id);

CREATE TABLE order_events (
    id          bigint           GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    order_id    bigint           NOT NULL REFERENCES orders ON DELETE RESTRICT,
    event_type  order_event_type NOT NULL,
    revision    integer          NOT NULL CHECK (revision > 0),  -- порядковый номер события заказа
    occurred_at timestamptz      NOT NULL DEFAULT clock_timestamp(),
    user_id     bigint           NOT NULL REFERENCES users ON DELETE RESTRICT,  -- кто выполнил действие
    UNIQUE (order_id, event_type),   -- каждое событие у заказа не больше одного раза
    UNIQUE (order_id, revision)      -- две параллельные правки не получат одну ревизию
);
CREATE INDEX order_events_time_idx ON order_events(event_type, occurred_at);


-- =====================================================================
-- Баллы: операции и проводки (ledger)
-- =====================================================================

-- Операция — одно бизнес-действие с баллами. Отмена записывается новой
-- операцией со ссылкой на исходную (original_operation_id).
CREATE TABLE operations (
    id                    bigint         GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    type                  operation_type NOT NULL,
    student_id            bigint         NOT NULL REFERENCES students ON DELETE RESTRICT,
    attendance_id         bigint         REFERENCES attendances ON DELETE RESTRICT,  -- основание: отметка
    order_id              bigint         REFERENCES orders ON DELETE RESTRICT,       -- основание: заказ
    user_id               bigint         REFERENCES users ON DELETE RESTRICT,        -- кто выполнил
    db_user               name           NOT NULL DEFAULT session_user,
    idempotency_key       uuid           NOT NULL,   -- ключ повтора запроса
    original_operation_id bigint         UNIQUE REFERENCES operations ON DELETE RESTRICT,  -- что отменяет
    created_at            timestamptz    NOT NULL DEFAULT clock_timestamp(),
        -- нужен для составного внешнего ключа из ledger
    UNIQUE (id, student_id),
    -- ровно одно основание: отметка или заказ
    CHECK (num_nonnulls(attendance_id, order_id) = 1),
    -- операции посещения ссылаются на отметку, операции заказа — на заказ
    CHECK ((type IN ('attendance_award', 'attendance_reversal')) = (attendance_id IS NOT NULL)),
    -- отмены и возвраты всегда ссылаются на исходную операцию
    CHECK ((type IN ('attendance_reversal', 'order_cancel', 'order_refund')) = (original_operation_id IS NOT NULL))
);
-- Ключ повтора уникален для пользователя приложения ...
CREATE UNIQUE INDEX operations_user_key ON operations(user_id, idempotency_key) WHERE user_id IS NOT NULL;
-- ... а без пользователя — для логина БД (фоновые и технические операции).
CREATE UNIQUE INDEX operations_db_key ON operations(db_user, idempotency_key) WHERE user_id IS NULL;
-- У заказа одна покупка.
CREATE UNIQUE INDEX operations_order_purchase_key ON operations(order_id) WHERE type = 'order_purchase';
CREATE INDEX operations_attendance_idx ON operations(attendance_id);
CREATE INDEX operations_student_idx    ON operations(student_id, created_at DESC, id DESC);
CREATE INDEX operations_order_idx      ON operations(order_id);

-- Неизменяемые движения баллов. Сумма по студенту = его баланс.
CREATE TABLE ledger (
    id           bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    operation_id bigint      NOT NULL,
    student_id   bigint      NOT NULL REFERENCES students ON DELETE RESTRICT,
    amount       bigint      NOT NULL CHECK (amount <> 0),  -- плюс начисление, минус списание
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- движение относится к операции того же студента
    FOREIGN KEY (operation_id, student_id) REFERENCES operations(id, student_id) ON DELETE RESTRICT
);
CREATE INDEX ledger_operation_idx ON ledger(operation_id);
CREATE INDEX ledger_student_idx   ON ledger(student_id, id);


-- =====================================================================
-- Вход в систему: сессии и одноразовые коды
-- =====================================================================

-- Хранится только хеш токена сессии (SHA-256, 32 байта).
CREATE TABLE sessions (
    token_hash   bytea       PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id      bigint      NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > created_at)
);
CREATE INDEX sessions_user_idx   ON sessions(user_id);
CREATE INDEX sessions_expiry_idx ON sessions(expires_at);

-- Один актуальный код на почту и назначение вместе со счётчиками ошибок.
-- Внешнего ключа на users нет: код регистрации выдаётся до создания аккаунта.
-- Таблица не попадает в журнал изменений.
CREATE TABLE auth_codes (
    email                varchar(255) NOT NULL,
    purpose              text         NOT NULL CHECK (purpose IN ('registration', 'password_reset')),
    code_mac             bytea        NOT NULL CHECK (octet_length(code_mac) = 32),  -- HMAC кода, не сам код
    issued_at            timestamptz  NOT NULL,
    expires_at           timestamptz  NOT NULL,
    consumed_at          timestamptz,                -- когда код погашен
    code_failures        smallint     NOT NULL DEFAULT 0 CHECK (code_failures BETWEEN 0 AND 5),
    failure_window_start timestamptz,                -- окно общего лимита ошибок
    failure_window_end   timestamptz,
    window_failures      smallint     NOT NULL DEFAULT 0,
    PRIMARY KEY (email, purpose),
    CHECK (email = lower(email) AND email = btrim(email) AND email ~ '^[^@\s]+@[a-z0-9.-]+$'),
    CHECK (expires_at > issued_at),
    CHECK (consumed_at IS NULL OR consumed_at >= issued_at),
    -- окно ошибок либо не открыто совсем, либо открыто полностью и содержит 1–5 ошибок
    CHECK (
        (failure_window_start IS NULL AND failure_window_end IS NULL AND window_failures = 0)
        OR
        (failure_window_start IS NOT NULL AND failure_window_end IS NOT NULL
         AND failure_window_end > failure_window_start AND window_failures BETWEEN 1 AND 5)
    )
);

-- Установщик один раз записывает, какой набор данных загружен.
-- Повторные запуски сервера данные не трогают.
CREATE TABLE installation (
    singleton    boolean     PRIMARY KEY DEFAULT true CHECK (singleton),  -- в таблице всегда одна строка
    dataset      text        NOT NULL CHECK (dataset IN ('empty','demo')),
    installed_at timestamptz NOT NULL DEFAULT now()
);
