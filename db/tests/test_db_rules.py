"""Technical PostgreSQL guarantees. Business scenarios belong to Go/API tests."""
import os
from contextlib import contextmanager
from uuid import uuid4

import psycopg
import pytest


def connect(user='mai_app'):
    connection = psycopg.connect(
        host=os.getenv('DB_HOST', '127.0.0.1'),
        port=os.getenv('DB_PORT', '5432'),
        dbname=os.getenv('DB_NAME', 'mai_points'),
        user=user,
        autocommit=True,
    )
    connection.execute("SET statement_timeout = '10s'")
    return connection


def scalar(connection, query, *parameters):
    return connection.execute(query, parameters).fetchone()[0]


@contextmanager
def rejected(connection, sqlstate, constraint=None):
    with pytest.raises(psycopg.Error) as error:
        with connection.transaction():
            yield
    assert error.value.sqlstate == sqlstate, str(error.value)
    if constraint is not None:
        assert error.value.diag.constraint_name == constraint


@pytest.fixture
def world():
    tag = uuid4().hex
    with connect() as connection:
        with connection.transaction():
            faculty = scalar(connection, 'INSERT INTO faculties(name) VALUES (%s) RETURNING id', tag)
            group = scalar(connection, 'INSERT INTO groups(number,course,faculty_id) VALUES (%s,1,%s) RETURNING id', tag[:25], faculty)
            users = []
            for number in range(2):
                user = scalar(connection, """INSERT INTO users(email,password_hash,full_name,consent_at,consent_version)
                    VALUES (%s,'fixture-hash','Fictional Person',now(),'v1') RETURNING id""", f'{tag}.{number}@mai.education')
                connection.execute('INSERT INTO students(id,group_id) VALUES (%s,%s)', (user, group))
                connection.execute('INSERT INTO balances(student_id) VALUES (%s)', (user,))
                users.append(user)
            teacher = scalar(connection, "INSERT INTO teachers(full_name,mai_code) VALUES ('Fictional Teacher',%s) RETURNING id", tag)
            subject = scalar(connection, 'INSERT INTO subjects(name) VALUES (%s) RETURNING id', tag)
            lesson = scalar(connection, """INSERT INTO lessons(lesson_date,kind,teacher_id,subject_id,slot_no)
                VALUES (current_date,'lecture',%s,%s,1) RETURNING id""", teacher, subject)
            connection.execute('INSERT INTO lesson_groups VALUES (%s,%s)', (lesson, group))
            attendance = scalar(connection, """INSERT INTO attendances(status,lesson_id,group_id,student_id)
                VALUES ('present',%s,%s,%s) RETURNING id""", lesson, group, users[0])
            product = scalar(connection, "INSERT INTO products(name,price,stock) VALUES ('Fixture mug',8,3) RETURNING id")
    return dict(student=users[0], second=users[1], group=group, teacher=teacher,
                subject=subject, lesson=lesson, attendance=attendance, product=product)


def insert_operation(connection, world, amount=10, key=None):
    # Test-fixture posting. This helper deliberately has no business checks.
    connection.execute('SELECT 1 FROM balances WHERE student_id=%s FOR UPDATE', (world['student'],))
    operation = scalar(connection, """INSERT INTO operations(type,student_id,attendance_id,user_id,idempotency_key)
        VALUES ('attendance_award',%s,%s,%s,%s) RETURNING id""",
        world['student'], world['attendance'], world['student'], key or uuid4())
    connection.execute('INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,%s)',
                       (operation, world['student'], amount))
    return operation


def test_only_technical_and_read_only_report_functions_are_installed():
    with connect() as connection:
        functions = connection.execute("""SELECT p.proname, p.provolatile, p.prosecdef FROM pg_proc p
            JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='mai' ORDER BY p.proname""").fetchall()
    names = [name for name, _, _ in functions]
    assert names == ['attendance_rate', 'audit_row', 'ledger_apply',
                     'refresh_attendance_by_group_month', 'semester_report']
    # Report functions only read data and run with the caller's rights.
    for name, volatility, security_definer in functions:
        if name in ('attendance_rate', 'semester_report'):
            assert (volatility, security_definer) == ('s', False), name
    # Пересчёт материализованного представления работает с правами владельца.
    assert ('refresh_attendance_by_group_month', 'v', True) in functions


def test_attendance_rate_uses_api_formula_and_inclusive_period(world):
    with connect() as connection:
        with connection.transaction():
            lesson = scalar(connection, """INSERT INTO lessons(lesson_date,kind,teacher_id,subject_id,slot_no)
                VALUES (current_date - 1,'lecture',%s,%s,2) RETURNING id""", world['teacher'], world['subject'])
            connection.execute('INSERT INTO lesson_groups VALUES (%s,%s)', (lesson, world['group']))
            for student, status in ((world['student'], 'absent'), (world['second'], 'absent')):
                connection.execute("""INSERT INTO attendances(status,lesson_id,group_id,student_id)
                    VALUES (%s,%s,%s,%s)""", (status, lesson, world['group'], student))
    with connect('mai_report') as connection:
        rate = lambda student, start, end: scalar(  # noqa: E731
            connection, 'SELECT attendance_rate(%s, current_date + %s, current_date + %s)', student, start, end)
        assert rate(world['student'], -1, 0) == 50     # present today, absent yesterday
        assert rate(world['student'], 0, 0) == 100     # both bounds are inclusive
        assert rate(world['second'], -1, 0) == 0
        assert rate(world['second'], 1, 2) is None     # no marks in the period
        with rejected(connection, '22023'):
            rate(world['student'], 0, -1)


def test_semester_report_is_callable_by_report_role_and_validates_input():
    with connect('mai_report') as connection:
        row = connection.execute("SELECT * FROM semester_report('2019-09-01', '2020-02-01')").fetchone()
        assert row == (0, 0, None, 0, 0, None, None)
        with rejected(connection, '22023'):
            connection.execute("SELECT * FROM semester_report('2020-02-01', '2019-09-01')")
        with rejected(connection, '22023'):
            connection.execute("SELECT * FROM semester_report('2019-09-01', '2020-02-01', NULL, 11, 10)")
        with rejected(connection, '42501'):
            connection.execute('SELECT * FROM ledger')


def test_reference_seed_contains_all_application_roles():
    with connect() as connection:
        assert connection.execute('SELECT code FROM roles ORDER BY code').fetchall() == [('admin',), ('shop',), ('teacher',)]


def test_ledger_projection_commits_and_rolls_back_with_posting(world):
    with connect() as connection:
        with connection.transaction():
            insert_operation(connection, world)
        assert scalar(connection, 'SELECT value FROM balances WHERE student_id=%s', world['student']) == 10
        with pytest.raises(RuntimeError):
            with connection.transaction():
                insert_operation(connection, world, 4)
                raise RuntimeError('fixture rollback')
        assert scalar(connection, 'SELECT value FROM balances WHERE student_id=%s', world['student']) == 10
        assert scalar(connection, 'SELECT sum(amount) FROM ledger WHERE student_id=%s', world['student']) == 10


def test_posting_in_savepoint_updates_balance_in_outer_transaction(world):
    with connect() as connection:
        with connection.transaction():
            with connection.transaction():
                operation = insert_operation(connection, world)
            connection.execute('INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,1)',
                               (operation, world['student']))
        assert scalar(connection, 'SELECT value FROM balances WHERE student_id=%s', world['student']) == 11


def test_signed_balance_supports_full_compensation(world):
    with connect() as connection:
        with connection.transaction():
            original = insert_operation(connection, world, 10)
            reversal = scalar(connection, """INSERT INTO operations
                (type,student_id,attendance_id,user_id,idempotency_key,original_operation_id)
                VALUES ('attendance_reversal',%s,%s,%s,%s,%s) RETURNING id""",
                world['student'], world['attendance'], world['student'], uuid4(), original)
            connection.execute('INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,-10)',
                               (reversal, world['student']))
        # Reconciliation is allowed to repair the projection directly with audit.
        connection.execute("SELECT set_config('app.reason','reconcile',false)")
        connection.execute('UPDATE balances SET value=-8 WHERE student_id=%s', (world['student'],))
        assert scalar(connection, 'SELECT value FROM balances WHERE student_id=%s', world['student']) == -8
        assert scalar(connection, "SELECT count(*) FROM audit_log WHERE table_name='balances' AND new_value->>'_reason'='reconcile'") >= 1


def test_projection_and_audit_triggers_cover_expected_tables():
    with connect() as connection:
        triggers = connection.execute("""
            SELECT c.relname, t.tgname, p.proname, t.tgenabled
            FROM pg_trigger t
            JOIN pg_class c ON c.oid = t.tgrelid
            JOIN pg_proc p ON p.oid = t.tgfoid
            WHERE c.relnamespace = 'mai'::regnamespace
              AND NOT t.tgisinternal
        """).fetchall()
        tables = {'users', 'roles', 'user_roles', 'parameters', 'faculties', 'groups',
                  'students', 'balances', 'teachers', 'subjects', 'time_slots', 'lessons',
                  'lesson_groups', 'attendances', 'products', 'orders', 'order_events',
                  'operations', 'ledger'}
        expected = {(table, 'audit', 'audit_row', 'O') for table in tables}
        expected.add(('ledger', 'ledger_balance', 'ledger_apply', 'O'))
        assert set(triggers) == expected


def test_ledger_student_matches_operation_composite_fk(world):
    with connect() as connection:
        with connection.transaction():
            operation = insert_operation(connection, world)
            with rejected(connection, '23503', 'ledger_operation_id_student_id_fkey'):
                connection.execute('INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,1)',
                                   (operation, world['second']))


def test_unique_attendance(world):
    with connect() as connection:
        with rejected(connection, '23505', 'attendances_lesson_id_student_id_key'):
            connection.execute("INSERT INTO attendances(status,lesson_id,group_id,student_id) VALUES ('absent',%s,%s,%s)",
                               (world['lesson'], world['group'], world['student']))


def test_attendance_historical_group_fk(world):
    with connect() as connection:
        group = scalar(connection, """INSERT INTO groups(number,course,faculty_id)
            SELECT %s,1,faculty_id FROM groups WHERE id=%s RETURNING id""", uuid4().hex[:25], world['group'])
        with rejected(connection, '23503', 'attendances_lesson_id_group_id_fkey'):
            connection.execute("INSERT INTO attendances(status,lesson_id,group_id,student_id) VALUES ('absent',%s,%s,%s)",
                               (world['lesson'], group, world['second']))


@pytest.mark.parametrize('assignment', ['stock=-1', 'price=0'])
def test_product_constraints(world, assignment):
    with connect() as connection:
        with rejected(connection, '23514', 'products_stock_check' if assignment.startswith('stock') else 'products_price_check'):
            connection.execute('UPDATE products SET ' + assignment + ' WHERE id=%s', (world['product'],))


def test_operation_keys_are_unique_per_actor(world):
    key = uuid4()
    with connect() as connection:
        with connection.transaction():
            insert_operation(connection, world, key=key)
            with rejected(connection, '23505', 'operations_user_key'):
                insert_operation(connection, world, key=key)
            connection.execute("""INSERT INTO operations(type,student_id,attendance_id,user_id,idempotency_key)
                VALUES ('attendance_award',%s,%s,%s,%s)""", (world['student'], world['attendance'], world['second'], key))


def test_background_operation_key_scope(world):
    key = uuid4()
    with connect() as connection:
        connection.execute("INSERT INTO operations(type,student_id,attendance_id,idempotency_key) VALUES ('attendance_award',%s,%s,%s)",
                           (world['student'], world['attendance'], key))
        with rejected(connection, '23505', 'operations_db_key'):
            connection.execute("INSERT INTO operations(type,student_id,attendance_id,idempotency_key) VALUES ('attendance_award',%s,%s,%s)",
                               (world['student'], world['attendance'], key))


def test_one_compensation_per_original(world):
    with connect() as connection:
        with connection.transaction():
            original = insert_operation(connection, world)
            query = """INSERT INTO operations(type,student_id,attendance_id,idempotency_key,original_operation_id)
                VALUES ('attendance_reversal',%s,%s,%s,%s)"""
            connection.execute(query, (world['student'], world['attendance'], uuid4(), original))
            with rejected(connection, '23505', 'operations_original_operation_id_key'):
                connection.execute(query, (world['student'], world['attendance'], uuid4(), original))


@pytest.mark.parametrize('table', ['operations', 'ledger', 'orders', 'order_events', 'audit_log'])
def test_history_dml_is_not_granted(table):
    with connect() as connection:
        for privilege in ('UPDATE', 'DELETE', 'TRUNCATE'):
            assert not scalar(connection, 'SELECT has_table_privilege(current_user,%s,%s)', 'mai.' + table, privilege)
        with rejected(connection, '42501'):
            connection.execute('DELETE FROM ' + table)


def test_history_columns_are_protected_by_grants():
    with connect() as connection:
        for table, allowed in (
            ('orders', {'id'}),  # Нужно для SELECT FOR UPDATE.
            ('lessons', {'attendance_submitted_at', 'attendance_version'}),
            ('attendances', {'status', 'marked_at'}),
            ('lesson_groups', set()),
            ('operations', set()),
            ('ledger', set()),
            ('audit_log', set()),
            ('order_events', set()),
        ):
            updatable = connection.execute("""
                SELECT attname
                FROM pg_attribute
                WHERE attrelid = %s::regclass
                  AND attnum > 0
                  AND NOT attisdropped
                  AND has_column_privilege(current_user, attrelid, attnum, 'UPDATE')
            """, ('mai.' + table,)).fetchall()
            assert {row[0] for row in updatable} == allowed, table
        assert not scalar(connection, "SELECT has_column_privilege(current_user,'mai.operations','db_user','INSERT')")


def test_history_has_no_creation_xid():
    with connect() as connection:
        assert not scalar(connection, """
            SELECT EXISTS (
                SELECT 1
                FROM information_schema.columns
                WHERE table_schema = 'mai'
                  AND table_name IN ('lessons', 'operations')
                  AND column_name = 'creation_xid'
            )
        """)


def test_lesson_and_attendance_identity_are_read_only_for_application(world):
    with connect() as connection:
        with rejected(connection, '42501'):
            connection.execute("UPDATE lessons SET room='Other' WHERE id=%s", (world['lesson'],))
        with rejected(connection, '42501'):
            connection.execute('UPDATE attendances SET student_id=%s WHERE id=%s',
                               (world['second'], world['attendance']))
        with rejected(connection, '42501'):
            connection.execute('DELETE FROM lesson_groups WHERE lesson_id=%s', (world['lesson'],))


def test_audit_filters_personal_values_and_records_changed_fields(world):
    with connect() as connection:
        with connection.transaction():
            connection.execute("SELECT set_config('app.user_id',%s,true)", (str(world['student']),))
            connection.execute("SELECT set_config('app.reason','profile_correction',true)")
            connection.execute("UPDATE users SET full_name='Updated Person' WHERE id=%s", (world['student'],))
        row = connection.execute("""SELECT old_value,new_value,user_id,db_user FROM audit_log
            WHERE table_name='users' AND record_id=%s ORDER BY id DESC LIMIT 1""", (str(world['student']),)).fetchone()
        for data in row[:2]:
            assert not {'email', 'full_name', 'password_hash'} & data.keys()
        assert 'full_name' in row[1]['_changed_fields']
        assert row[1]['_reason'] == 'profile_correction'
        assert row[2:] == (world['student'], 'mai_app')
        assert 'Updated Person' not in str(row[:2])
    with connect('mai_migrator') as owner:
        with owner.transaction():
            owner.execute("SET LOCAL ROLE mai_owner")
            owner.execute("UPDATE teachers SET email='private@mai.ru',full_name='Private Teacher' WHERE id=%s", (world['teacher'],))
        old, new, db_user = owner.execute("""SELECT old_value,new_value,db_user FROM audit_log
            WHERE table_name='teachers' AND record_id=%s ORDER BY id DESC LIMIT 1""", (str(world['teacher']),)).fetchone()
        assert not {'email', 'full_name'} & new.keys()
        assert db_user == 'mai_migrator'


def test_audit_failure_rolls_back_business_dml(world):
    with connect() as connection:
        with rejected(connection, '23503', 'audit_log_user_id_fkey'):
            connection.execute("SELECT set_config('app.user_id','-1',true)")
            connection.execute('UPDATE products SET stock=stock+1 WHERE id=%s', (world['product'],))
        assert scalar(connection, 'SELECT stock FROM products WHERE id=%s', world['product']) == 3


def test_sessions_are_writable_without_secret_audit(world):
    with connect() as connection:
        token = bytes.fromhex(uuid4().hex + uuid4().hex)
        connection.execute("INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (%s,%s,now()+interval '14 days')", (token, world['student']))
        connection.execute('DELETE FROM sessions WHERE token_hash=%s', (token,))
        assert scalar(connection, "SELECT count(*) FROM audit_log WHERE table_name='sessions'") == 0


def test_auth_codes_retain_budget_without_audit():
    email = uuid4().hex + '@mai.education'
    with connect() as connection:
        connection.execute("""INSERT INTO auth_codes(email,purpose,code_mac,issued_at,expires_at)
            VALUES (%s,'registration',%s,now(),now()+interval '15 minutes')""", (email, bytes(32)))
        connection.execute("""UPDATE auth_codes SET consumed_at=issued_at,code_failures=2,
            failure_window_start=issued_at,failure_window_end=expires_at,window_failures=2 WHERE email=%s""", (email,))
        connection.execute('UPDATE auth_codes SET consumed_at=NULL,code_failures=0 WHERE email=%s', (email,))
        assert scalar(connection, 'SELECT window_failures FROM auth_codes WHERE email=%s', email) == 2
        assert scalar(connection, "SELECT count(*) FROM audit_log WHERE table_name='auth_codes'") == 0


@pytest.mark.parametrize('assignment', [
    "purpose='other'", "email='UPPER@mai.education'", "code_mac=decode('00','hex')",
    'expires_at=issued_at', "consumed_at=issued_at-interval '1 second'",
    'code_failures=6', 'window_failures=6',
    'failure_window_start=issued_at, failure_window_end=expires_at, window_failures=6',
    'failure_window_start=issued_at, failure_window_end=expires_at, window_failures=0',
    'failure_window_start=issued_at', 'failure_window_end=expires_at', 'window_failures=1',
])
def test_auth_codes_reject_invalid_state(assignment):
    email = uuid4().hex + '@mai.education'
    with connect() as connection:
        connection.execute("""INSERT INTO auth_codes(email,purpose,code_mac,issued_at,expires_at)
            VALUES (%s,'registration',%s,now(),now()+interval '15 minutes')""", (email, bytes(32)))
        with rejected(connection, '23514'):
            connection.execute('UPDATE auth_codes SET ' + assignment + ' WHERE email=%s', (email,))


def test_order_creation_time_and_revision_projection(world):
    with connect() as connection:
        with connection.transaction():
            order = scalar(connection, """INSERT INTO orders(pickup_code,purchase_price,student_id,product_id)
                VALUES (%s,8,%s,%s) RETURNING id""", uuid4().hex[:6].upper().translate(str.maketrans('01IL', '23JK')), world['student'], world['product'])
            created = scalar(connection, 'SELECT created_at FROM orders WHERE id=%s', order)
            for event, revision in [('placed', 1), ('issued', 2)]:
                connection.execute('INSERT INTO order_events(order_id,event_type,revision,occurred_at,user_id) VALUES (%s,%s,%s,%s,%s)',
                                   (order, event, revision, created, world['student']))
            with rejected(connection, '23505', 'order_events_order_id_revision_key'):
                connection.execute("INSERT INTO order_events(order_id,event_type,revision,user_id) VALUES (%s,'returned',2,%s)", (order, world['student']))
        assert scalar(connection, 'SELECT status FROM v_orders WHERE id=%s', order) == 'issued'
        assert scalar(connection, 'SELECT created_at=placed_at FROM v_orders WHERE id=%s', order)


def test_report_role_only_reads_approved_views():
    with connect('mai_report') as connection:
        assert scalar(connection, 'SELECT count(*) FROM m_point_movements') >= 1
        assert scalar(connection, 'SELECT count(*) FROM mv_attendance_by_group_month') >= 1
        with rejected(connection, '42501'):
            connection.execute('SELECT * FROM users')
        with rejected(connection, '42501'):
            connection.execute('SELECT * FROM auth_codes')


def test_bootstrap_role_can_assign_admin(world):
    with connect('admin_test') as connection:
        connection.execute("INSERT INTO user_roles(user_id,role_id) SELECT %s,id FROM roles WHERE code='admin'", (world['student'],))
        assert scalar(connection, 'SELECT count(*) FROM user_roles WHERE user_id=%s', world['student']) == 1
        with rejected(connection, '42501'):
            connection.execute('UPDATE users SET is_active=false WHERE id=%s', (world['student'],))


def test_audit_insert_delete_never_preserves_teacher_personal_values():
    with connect('mai_migrator') as owner:
        teacher = scalar(owner, """INSERT INTO teachers(full_name,email)
            VALUES ('Private Teacher','private@mai.ru') RETURNING id""")
        owner.execute('DELETE FROM teachers WHERE id=%s', (teacher,))
        rows = owner.execute("""SELECT old_value,new_value FROM audit_log
            WHERE table_name='teachers' AND record_id=%s ORDER BY id""", (str(teacher),)).fetchall()
        assert len(rows) == 2
        for old_data, new_data in rows:
            data = new_data if new_data is not None else old_data
            assert not {'email', 'full_name'} & data.keys()
            assert {'email', 'full_name'} <= set(data['_changed_fields'])
            assert 'private@mai.ru' not in str(data)
            assert 'Private Teacher' not in str(data)


def test_missing_balance_rolls_back_operation_and_ledger(world):
    with connect('mai_migrator') as owner:
        owner.execute('DELETE FROM balances WHERE student_id=%s', (world['student'],))
    with connect() as connection:
        with rejected(connection, '23503', 'ledger_balance_required'):
            insert_operation(connection, world)
        assert scalar(connection, 'SELECT count(*) FROM operations WHERE student_id=%s', world['student']) == 0
        assert scalar(connection, 'SELECT count(*) FROM ledger WHERE student_id=%s', world['student']) == 0


def test_concurrent_postings_keep_projection_equal_to_ledger(world):
    from concurrent.futures import ThreadPoolExecutor

    def post(slot):
        with connect() as connection:
            with connection.transaction():
                lesson = scalar(connection, """INSERT INTO lessons(lesson_date,kind,teacher_id,subject_id,slot_no)
                    VALUES (current_date,'lecture',%s,%s,%s) RETURNING id""", world['teacher'], world['subject'], slot)
                connection.execute('INSERT INTO lesson_groups VALUES (%s,%s)', (lesson, world['group']))
                attendance = scalar(connection, """INSERT INTO attendances(status,lesson_id,group_id,student_id)
                    VALUES ('present',%s,%s,%s) RETURNING id""", lesson, world['group'], world['student'])
                fixture = dict(world, attendance=attendance)
                return insert_operation(connection, fixture)

    with ThreadPoolExecutor(max_workers=2) as pool:
        operations = list(pool.map(post, [2, 3]))
    assert len(set(operations)) == 2
    with connect() as connection:
        assert scalar(connection, 'SELECT value FROM balances WHERE student_id=%s', world['student']) == 20
        assert scalar(connection, 'SELECT sum(amount) FROM ledger WHERE student_id=%s', world['student']) == 20


def test_parameter_change_records_existing_administrator(world):
    with connect() as connection:
        with connection.transaction():
            connection.execute("UPDATE parameters SET value = value, updated_by = %s, updated_at = now() "
                               "WHERE code = 'return_days'", (world['student'],))
            assert scalar(connection, "SELECT updated_by FROM parameters WHERE code = 'return_days'") == world['student']
            connection.execute("UPDATE parameters SET updated_by = NULL WHERE code = 'return_days'")
        with rejected(connection, '23503', 'parameters_updated_by_fkey'):
            connection.execute("UPDATE parameters SET updated_by = -1 WHERE code = 'return_days'")


def test_bp21_audit_records_operation_type(world):
    # Тип операции пишет триггер из TG_OP, приложение его не передаёт.
    with connect() as connection:
        connection.execute('UPDATE products SET stock=stock+1 WHERE id=%s', (world['product'],))
        rows = connection.execute("""SELECT action FROM audit_log
            WHERE table_name='products' AND record_id=%s ORDER BY id""", (str(world['product']),)).fetchall()
        assert [row[0] for row in rows] == ['INSERT', 'UPDATE']
    with connect('mai_migrator') as owner:
        with owner.transaction():
            owner.execute('SET LOCAL ROLE mai_owner')
            owner.execute('DELETE FROM user_roles WHERE user_id=%s', (world['student'],))
            owner.execute("""INSERT INTO user_roles(user_id,role_id) SELECT %s,id FROM roles WHERE code='shop'""", (world['student'],))
            owner.execute("""DELETE FROM user_roles WHERE user_id=%s""", (world['student'],))
        assert scalar(owner, """SELECT action FROM audit_log WHERE table_name='user_roles'
            AND record_id LIKE %s ORDER BY id DESC LIMIT 1""", f"{world['student']}:%") == 'DELETE'


@pytest.mark.parametrize('action', ['DELETE', 'OTHER'])
def test_audit_action_must_match_stored_values(action):
    # Запись, где тип операции противоречит old/new, отклоняется CHECK.
    with connect('mai_migrator') as owner:
        with rejected(owner, '23514', 'audit_log_action_values_check'):
            owner.execute('SET LOCAL ROLE mai_owner')
            owner.execute("""INSERT INTO audit_log(table_name,record_id,action,old_value,new_value)
                VALUES ('products','0',%s,NULL,'{}')""", (action,))


def test_attendance_matview_refreshes_by_function(world):
    # Сводка не видит новых отметок до пересчёта, после вызова функции видит.
    query = 'SELECT marks FROM mv_attendance_by_group_month WHERE group_id=%s'
    with connect() as connection:
        assert connection.execute(query, (world['group'],)).fetchone() is None
        refreshed = scalar(connection, 'SELECT refresh_attendance_by_group_month()')
        assert scalar(connection, query, world['group']) == 1
        assert scalar(connection, 'SELECT max(refreshed_at) FROM mv_attendance_by_group_month') == refreshed
        with rejected(connection, '42501'):
            connection.execute('REFRESH MATERIALIZED VIEW mv_attendance_by_group_month')
    with connect('mai_report') as connection:
        with rejected(connection, '42501'):
            connection.execute('SELECT refresh_attendance_by_group_month()')


def test_bp12_concurrency_demo_shows_anomaly_and_its_prevention():
    # Сценарии из db/demo/concurrency.py на тестовой базе: аномалия воспроизводится,
    # блокировка строки и повтор после 40001 её предотвращают.
    import sys
    from pathlib import Path
    sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'demo'))
    import concurrency
    dsn = (f"host={os.getenv('DB_HOST', '127.0.0.1')} port={os.getenv('DB_PORT', '5432')} "
           f"dbname={os.getenv('DB_NAME', 'mai_points')} user=mai_app")
    assert concurrency.rollback(dsn) == {'mug_stock': 1, 'audit_added': 0}
    assert concurrency.lost_update(dsn) == {'sold': 2, 'stock': 0}
    assert concurrency.for_update(dsn) == {'sold': 1, 'stock': 0}
    assert concurrency.serializable(dsn) == {'stock': 0, 'conflict': '40001', 'attempts': 2}


# ---------------------------------------------------------------------
# Бизнес-правила, которые гарантирует сама БД (номера из docs/requirements.md)
# ---------------------------------------------------------------------

def pickup_code():
    # Код выдачи без похожих символов: из hex убираем 0 и 1.
    return uuid4().hex[:6].upper().translate(str.maketrans('01', '23'))


def test_bp3_role_rights_are_fixed_reference_data():
    # Права ролей не меняются через приложение: справочник roles ему только для чтения,
    # а новую роль не добавить даже владельцу схемы — её код ограничен CHECK.
    with connect() as connection:
        for privilege in ('INSERT', 'UPDATE', 'DELETE', 'TRUNCATE'):
            assert not scalar(connection, "SELECT has_table_privilege(current_user,'mai.roles',%s)", privilege)
        with rejected(connection, '42501'):
            connection.execute("UPDATE roles SET name='Суперпреподаватель' WHERE code='teacher'")
    with connect('mai_migrator') as owner:
        with rejected(owner, '23514', 'roles_code_check'):
            owner.execute('SET LOCAL ROLE mai_owner')
            owner.execute("INSERT INTO roles(code,name) VALUES ('superuser','Всё можно')")


def test_bp6_points_require_student_record(world):
    # Сотрудник без записи students не имеет баланса и не может получить движение баллов.
    with connect() as connection:
        staff = scalar(connection, """INSERT INTO users(email,password_hash,full_name,consent_at,consent_version)
            VALUES (%s,'fixture-hash','Fictional Staff',now(),'v1') RETURNING id""", f'{uuid4().hex}@mai.ru')
        with rejected(connection, '23503', 'balances_student_id_fkey'):
            connection.execute('INSERT INTO balances(student_id) VALUES (%s)', (staff,))
        with rejected(connection, '23503', 'operations_student_id_fkey'):
            connection.execute("""INSERT INTO operations(type,student_id,attendance_id,user_id,idempotency_key)
                VALUES ('attendance_award',%s,%s,%s,%s)""", (staff, world['attendance'], world['student'], uuid4()))
        # ledger.student_id ссылается на students.
        assert scalar(connection, """SELECT count(*) FROM pg_constraint
            WHERE conname='ledger_student_id_fkey' AND conrelid='mai.ledger'::regclass
              AND confrelid='mai.students'::regclass""") == 1
        # Движение относится к операции того же студента: чужую операцию не подставить.
        with connection.transaction():
            order = scalar(connection, """INSERT INTO orders(pickup_code,purchase_price,student_id,product_id)
                VALUES (%s,8,%s,%s) RETURNING id""", pickup_code(), world['student'], world['product'])
            operation = scalar(connection, """INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key)
                VALUES ('order_purchase',%s,%s,%s,%s) RETURNING id""", world['student'], order, world['student'], uuid4())
            with rejected(connection, '23503', 'ledger_operation_id_student_id_fkey'):
                connection.execute('INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,1)',
                                   (operation, world['second']))


def test_bp12_failed_purchase_leaves_no_trace(world):
    # Покупка в одной транзакции: заказ, событие, операция, движение и остаток.
    # Ошибка на последнем шаге (остаток ушёл бы в минус) откатывает всё, включая аудит.
    with connect() as connection:
        before = connection.execute("""SELECT (SELECT count(*) FROM orders WHERE product_id=%(p)s),
                                              (SELECT value FROM balances WHERE student_id=%(s)s),
                                              (SELECT stock FROM products WHERE id=%(p)s),
                                              (SELECT count(*) FROM audit_log)""",
                                    {'p': world['product'], 's': world['student']}).fetchone()
        with rejected(connection, '23514', 'products_stock_check'):
            connection.execute('SELECT 1 FROM balances WHERE student_id=%s FOR UPDATE', (world['student'],))
            connection.execute('SELECT 1 FROM products WHERE id=%s FOR UPDATE', (world['product'],))
            order = scalar(connection, """INSERT INTO orders(pickup_code,purchase_price,student_id,product_id)
                VALUES (%s,8,%s,%s) RETURNING id""", pickup_code(), world['student'], world['product'])
            connection.execute("INSERT INTO order_events(order_id,event_type,revision,user_id) VALUES (%s,'placed',1,%s)",
                               (order, world['student']))
            operation = scalar(connection, """INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key)
                VALUES ('order_purchase',%s,%s,%s,%s) RETURNING id""", world['student'], order, world['student'], uuid4())
            connection.execute('INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,-8)',
                               (operation, world['student']))
            connection.execute('UPDATE products SET stock = stock - 4 WHERE id=%s', (world['product'],))
        after = connection.execute("""SELECT (SELECT count(*) FROM orders WHERE product_id=%(p)s),
                                             (SELECT value FROM balances WHERE student_id=%(s)s),
                                             (SELECT stock FROM products WHERE id=%(p)s),
                                             (SELECT count(*) FROM audit_log)""",
                                   {'p': world['product'], 's': world['student']}).fetchone()
        assert after == before


def test_bp13_pickup_code_is_unique_and_unambiguous(world):
    # Код выдачи уникален и не содержит похожих символов I, L, O, 0, 1.
    code = pickup_code()
    query = 'INSERT INTO orders(pickup_code,purchase_price,student_id,product_id) VALUES (%s,8,%s,%s)'
    with connect() as connection:
        with connection.transaction():
            connection.execute(query, (code, world['student'], world['product']))
            with rejected(connection, '23505', 'orders_pickup_code_key'):
                connection.execute(query, (code, world['second'], world['product']))
            with rejected(connection, '23514', 'orders_pickup_code_check'):
                connection.execute(query, ('AB01LO', world['second'], world['product']))


def test_bp15_bp17_order_event_happens_once(world):
    # Ограничения PostgreSQL под отмену и возврат заказа: событие каждого типа одно,
    # покупка у заказа одна, а компенсация (отмена или возврат) у покупки тоже одна,
    # поэтому баллы второй раз не вернутся. Атомарность возврата баллов вместе с остатком
    # проверяют Go- и API-тесты (test_bp10_bp11_bp12_bp15_bp17_purchase_cancel_refunds_once).
    with connect() as connection:
        with connection.transaction():
            order = scalar(connection, """INSERT INTO orders(pickup_code,purchase_price,student_id,product_id)
                VALUES (%s,8,%s,%s) RETURNING id""", pickup_code(), world['student'], world['product'])
            for event, revision in [('placed', 1), ('cancelled', 2)]:
                connection.execute('INSERT INTO order_events(order_id,event_type,revision,user_id) VALUES (%s,%s,%s,%s)',
                                   (order, event, revision, world['student']))
            with rejected(connection, '23505', 'order_events_order_id_event_type_key'):
                connection.execute("INSERT INTO order_events(order_id,event_type,revision,user_id) VALUES (%s,'cancelled',3,%s)",
                                   (order, world['student']))
            # У заказа одна операция покупки.
            query = """INSERT INTO operations(type,student_id,order_id,user_id,idempotency_key)
                VALUES ('order_purchase',%s,%s,%s,%s) RETURNING id"""
            purchase = scalar(connection, query, world['student'], order, world['student'], uuid4())
            with rejected(connection, '23505', 'operations_order_purchase_key'):
                connection.execute(query, (world['student'], order, world['student'], uuid4()))
            # Списание и одна компенсация по отмене.
            ledger = 'INSERT INTO ledger(operation_id,student_id,amount) VALUES (%s,%s,%s)'
            connection.execute(ledger, (purchase, world['student'], -8))
            compensation = """INSERT INTO operations(type,student_id,order_id,original_operation_id,user_id,idempotency_key)
                VALUES (%s,%s,%s,%s,%s,%s) RETURNING id"""
            cancel = scalar(connection, compensation, 'order_cancel', world['student'], order, purchase,
                            world['student'], uuid4())
            connection.execute(ledger, (cancel, world['student'], 8))
            # Повторная отмена и возврат той же покупки невозможны.
            for kind in ('order_cancel', 'order_refund'):
                with rejected(connection, '23505', 'operations_original_operation_id_key'):
                    connection.execute(compensation, (kind, world['student'], order, purchase,
                                                      world['student'], uuid4()))
            # По заказу баллы вернулись ровно один раз: сумма движений равна нулю.
            assert scalar(connection, """SELECT sum(l.amount) FROM ledger l
                JOIN operations o ON o.id = l.operation_id WHERE o.order_id=%s""", order) == 0


def test_bp22_compensation_must_reference_original(world):
    # Отмена начисления — отдельная операция и обязательно ссылается на исходную.
    with connect() as connection:
        with rejected(connection, '23514', 'operations_check2'):
            connection.execute("""INSERT INTO operations(type,student_id,attendance_id,user_id,idempotency_key)
                VALUES ('attendance_reversal',%s,%s,%s,%s)""", (world['student'], world['attendance'], world['second'], uuid4()))
        with rejected(connection, '23514', 'operations_check'):
            connection.execute("""INSERT INTO operations(type,student_id,user_id,idempotency_key)
                VALUES ('attendance_award',%s,%s,%s)""", (world['student'], world['second'], uuid4()))
