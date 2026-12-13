-- Проверка семестровых показателей (функция semester_report через db/reports/semester.sql)
-- и представления m_sales_by_product на данных с известным ответом.
--
-- Запускается в пустой одноразовой БД после справочного seed
-- (db/tests/run.py и tests/load/run.py). Всё выполняется в транзакции,
-- которая в конце откатывается. При неверном результате скрипт падает
-- на делении на ноль (SELECT 1/0) — так psql сообщает об ошибке.
--
-- Данные: группа METRIC, 11 студентов, одно занятие в первый день
-- следующего месяца. Студенты 1–8 были, 9–10 не были, 11-й неактивен.
-- Студенты 1–7 купили кружку по 3 балла: 1 — выдан и возвращён через месяц,
-- 2 — отменён ровно на границе семестров, 3–6 — выданы, 7 — отменён сразу.

\set ON_ERROR_STOP on

BEGIN;
SET LOCAL ROLE mai_owner;
SET LOCAL search_path = mai, pg_catalog;

DO $$
DECLARE
    start_day date := (date_trunc('month', current_date) + interval '1 month')::date;  -- начало «первого семестра»
    spring    date := (start_day + interval '5 months')::date;                         -- начало второго
    faculty integer; grp integer; teacher integer; subject integer; product integer;
    tutor bigint; student bigint; ord bigint; lesson bigint; mark bigint; op bigint;
    price integer := 3;
BEGIN
    -- Справочники, преподаватель, занятие и товар.
    INSERT INTO faculties(name) VALUES ('Metric faculty') RETURNING id INTO faculty;
    INSERT INTO groups(number,course,faculty_id) VALUES ('METRIC',1,faculty) RETURNING id INTO grp;
    INSERT INTO users(email,full_name,password_hash,consent_at,consent_version)
    VALUES ('tutor@staff.fixture.invalid','Metric Tutor','fixture',now(),'v1') RETURNING id INTO tutor;
    INSERT INTO teachers(full_name,user_id) VALUES ('Metric Tutor',tutor) RETURNING id INTO teacher;
    INSERT INTO subjects(name) VALUES ('Metric lesson') RETURNING id INTO subject;
    INSERT INTO lessons(lesson_date,kind,teacher_id,subject_id,slot_no) VALUES(start_day,'practice',teacher,subject,1) RETURNING id INTO lesson;
    INSERT INTO lesson_groups VALUES(lesson,grp);
    INSERT INTO products(name,price,stock) VALUES('Metric mug',price,10) RETURNING id INTO product;
    FOR i IN 1..11 LOOP
        -- Студент i.
        INSERT INTO users(email,full_name,password_hash,consent_at,consent_version)
        VALUES(format('s%s@students.fixture.invalid',i),'Metric Student','fixture',now(),'v1') RETURNING id INTO student;
        INSERT INTO students VALUES(student,grp);
        INSERT INTO balances(student_id) VALUES(student);
        -- Неактивный студент не учитывается и ничего не делает.
        IF i=11 THEN
            UPDATE users SET is_active=false WHERE id=student;
            CONTINUE;
        END IF;
        -- Отметка: 1–8 были (и получили 10 баллов), 9–10 не были.
        INSERT INTO attendances(lesson_id,student_id,group_id,status)
        VALUES(lesson,student,grp,CASE WHEN i<=8 THEN 'present' ELSE 'absent' END::attendance_status) RETURNING id INTO mark;
        IF i<=8 THEN
            INSERT INTO operations(type,student_id,attendance_id,user_id,idempotency_key)
            VALUES('attendance_award',student,mark,tutor,gen_random_uuid()) RETURNING id INTO op;
            INSERT INTO ledger(operation_id,student_id,amount) VALUES(op,student,10);
        END IF;
        IF i>7 THEN CONTINUE; END IF;
        -- Заказы только у студентов 1–7 и только в первом семестре.
        INSERT INTO orders(pickup_code,purchase_price,student_id,product_id,created_at)
        VALUES('RPT22'||substr('ABCDEFG',i,1),price,student,product,start_day) RETURNING id INTO ord;
        INSERT INTO order_events(order_id,event_type,revision,occurred_at,user_id) VALUES(ord,'placed',1,start_day,student);
        INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key)
        VALUES('order_purchase',student,ord,student,gen_random_uuid()) RETURNING id INTO op;
        INSERT INTO ledger(operation_id,student_id,amount) VALUES(op,student,-price);
        IF i=7 THEN
            -- Отмена на следующий день: покупка не считается.
            INSERT INTO order_events(order_id,event_type,revision,occurred_at,user_id) VALUES(ord,'cancelled',2,start_day+1,student);
            INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key,original_operation_id)
            VALUES('order_cancel',student,ord,student,gen_random_uuid(),op) RETURNING id INTO op;
            INSERT INTO ledger(operation_id,student_id,amount) VALUES(op,student,price);
        ELSIF i=2 THEN
            -- Отмена ровно на исключающей границе: в первом семестре покупка ещё считается.
            INSERT INTO order_events(order_id,event_type,revision,occurred_at,user_id) VALUES(ord,'cancelled',2,spring,student);
            INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key,original_operation_id)
            VALUES('order_cancel',student,ord,student,gen_random_uuid(),op) RETURNING id INTO op;
            INSERT INTO ledger(operation_id,student_id,amount) VALUES(op,student,price);
        ELSE
            -- Выдача на следующий день, у студента 1 — возврат через месяц.
            INSERT INTO order_events(order_id,event_type,revision,occurred_at,user_id) VALUES(ord,'issued',2,start_day+1,tutor);
            IF i=1 THEN
                INSERT INTO order_events(order_id,event_type,revision,occurred_at,user_id) VALUES(ord,'returned',3,start_day+interval '1 month',tutor);
                INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key,original_operation_id)
                VALUES('order_refund',student,ord,tutor,gen_random_uuid(),op) RETURNING id INTO op;
                INSERT INTO ledger(operation_id,student_id,amount) VALUES(op,student,price);
            END IF;
        END IF;
    END LOOP;
END $$;

-- Дальше проверки от имени отчётной роли.
SET LOCAL ROLE mai_report;

-- Первый семестр: 10 активных, 6 покупателей (60 %), посещаемость 8/10 = 80 %,
-- база вуза 7/10 = 70 %, прирост 10 п. п.
SELECT (date_trunc('month',current_date)+interval '1 month')::date AS starts_on, ((date_trunc('month',current_date)+interval '1 month')::date+interval '5 months')::date AS ends_on \gset
\set baseline_present 7
\set baseline_marks 10
\set save_result first_
\ir semester.sql
SELECT :first_eligible=10 AND :first_buyers=6 AND :first_buyers_pct=60 AND :first_attendance_pct=80 AND :first_attendance_gain_pp=10 AS report_ok \gset
\if :report_ok
\else
SELECT 1/0 AS unexpected_first_semester;
\endif

-- Второй семестр: покупок и отметок нет, процент посещаемости NULL.
SELECT :'ends_on'::date AS starts_on, (:'ends_on'::date+interval '7 months')::date AS ends_on \gset
\set save_result second_
\ir semester.sql
SELECT :second_eligible=10 AND :second_buyers=0 AND :second_marks=0 AS report_ok \gset
\if :report_ok
\else
SELECT 1/0 AS unexpected_second_semester;
\endif
\if :{?second_attendance_pct}
SELECT 1/0 AS expected_null_attendance;
\endif

-- Период до регистрации студентов: никого нет, процент покупателей NULL.
SELECT (current_date-2) AS starts_on, (current_date-1) AS ends_on \gset
\set save_result empty_
\ir semester.sql
SELECT :empty_eligible=0 AND :empty_buyers=0 AS report_ok \gset
\if :report_ok
\else
SELECT 1/0 AS expected_empty_cohort;
\endif
\if :{?empty_buyers_pct}
SELECT 1/0 AS expected_null_purchasers;
\endif

-- Возврат относится к своему месяцу: в нём чистые продажи −1 и −3 балла.
SELECT month,issued,returned,net_sold,net_points FROM mai.m_sales_by_product WHERE name='Metric mug' ORDER BY month;
SELECT count(*)=1 AS returns_ok FROM mai.m_sales_by_product WHERE name='Metric mug' AND issued=0 AND returned=1 AND net_sold=-1 AND net_points=-3 \gset
\if :returns_ok
\else
SELECT 1/0 AS unexpected_return_month;
\endif
ROLLBACK;
