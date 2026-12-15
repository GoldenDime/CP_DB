"""Index benchmark on about 100 000 ledger rows in a disposable PostgreSQL 16 container.

Builds the load fixture (tests/load/seed.sql + 20 x add_history.sql), then measures
four typical queries with and without their indexes and the cost of inserting
5 000 ledger rows with and without secondary indexes. Every variant runs inside
a transaction that is rolled back, so all variants see the same data.

    python3 db/tests/perf.py [--repeat 7] [--json docs/db-optimization-results.json] [--keep]
"""
import argparse
from datetime import timedelta
import json
from pathlib import Path
import statistics
import subprocess
import time
from uuid import uuid4

import psycopg

ROOT = Path(__file__).resolve().parents[2]

# Query id, title, SQL with {student}, {day} placeholders, indexes removed in the "before" variant.
QUERIES = [
    ('Q1', 'История баллов студента, 20 последних операций',
     """SELECT o.id, o.type, o.created_at, l.amount
          FROM operations o JOIN ledger l ON l.operation_id = o.id
         WHERE o.student_id = {student}
         ORDER BY o.created_at DESC, o.id DESC LIMIT 20""",
     ['operations_student_idx', 'ledger_operation_idx']),
    ('Q2', 'Сверка баланса: сумма ledger одного студента',
     'SELECT sum(amount) FROM ledger WHERE student_id = {student}',
     ['ledger_student_idx']),
    ('Q3', 'Посещаемость студента за период (формула attendance_rate)',
     """SELECT round(100.0 * count(*) FILTER (WHERE a.status = 'present') / nullif(count(*), 0), 1)
          FROM attendances a JOIN lessons l ON l.id = a.lesson_id
         WHERE a.student_id = {student} AND l.lesson_date BETWEEN '{first}' AND '{last}'""",
     ['attendances_student_idx']),
    ('Q4a', 'Посещаемость групп за один день',
     """SELECT g.number, round(100.0 * count(*) FILTER (WHERE a.status = 'present') / count(*), 1)
          FROM attendances a JOIN lessons l ON l.id = a.lesson_id JOIN groups g ON g.id = a.group_id
         WHERE l.lesson_date = '{day}' GROUP BY g.number""",
     ['lessons_date_idx']),
    ('Q4b', 'Посещаемость групп за неделю',
     """SELECT g.number, round(100.0 * count(*) FILTER (WHERE a.status = 'present') / count(*), 1)
          FROM attendances a JOIN lessons l ON l.id = a.lesson_id JOIN groups g ON g.id = a.group_id
         WHERE l.lesson_date BETWEEN '{day}'::date - 6 AND '{day}' GROUP BY g.number""",
     ['lessons_date_idx']),
]

LEDGER_SECONDARY = ['ledger_operation_idx', 'ledger_student_idx']

# Same rows as tests/load/add_history.sql up to the ledger insert.
PREPARE_BATCH = """
CREATE TEMP TABLE batch ON COMMIT DROP AS
WITH lesson_day AS (
    SELECT (SELECT min(lesson_date) FROM lessons) - 1 AS value
), created AS (
    INSERT INTO lessons(lesson_date, kind, teacher_id, subject_id, slot_no, attendance_submitted_at, attendance_version)
    SELECT d.value, 'practice', t.id, s.id, 1, now(), 1
      FROM teachers t JOIN subjects s ON s.name = 'Load course' CROSS JOIN lesson_day d
     WHERE t.mai_code ~ '^load-t[0-9]+$' AND substring(t.mai_code FROM '[0-9]+')::int <= 200
    RETURNING id, teacher_id
), linked AS (
    INSERT INTO lesson_groups(lesson_id, group_id)
    SELECT c.id, g.id FROM created c JOIN teachers t ON t.id = c.teacher_id
      JOIN groups g ON g.number = 'LOAD-' || substring(t.mai_code FROM '[0-9]+')
    RETURNING lesson_id, group_id
), marked AS (
    INSERT INTO attendances(lesson_id, group_id, student_id, status)
    SELECT lg.lesson_id, lg.group_id, s.id, 'present' FROM linked lg JOIN students s USING (group_id)
    RETURNING id, lesson_id, student_id
), awarded AS (
    INSERT INTO operations(type, student_id, attendance_id, user_id, idempotency_key)
    SELECT 'attendance_award', m.student_id, m.id, t.user_id, gen_random_uuid()
      FROM marked m JOIN created c ON c.id = m.lesson_id JOIN teachers t ON t.id = c.teacher_id
    RETURNING id, student_id
)
SELECT id, student_id FROM awarded
"""
INSERT_LEDGER = 'INSERT INTO ledger(operation_id, student_id, amount) SELECT id, student_id, 1 FROM batch'


def sh(*args, **kwargs):
    return subprocess.run(
        args,
        check=True,
        text=True,
        encoding='utf-8',
        **kwargs,
    )


def psql(container, user, sql, *variables, database='mai_points'):
    arguments = [item for v in variables for item in ('-v', v)]
    sh('docker', 'exec', '-i', container, 'psql', '-X', '-q', '-U', user, '-d', database,
       '-v', 'ON_ERROR_STOP=1', *arguments, input=sql, stdout=subprocess.DEVNULL)


def build(container):
    sh('docker', 'run', '--name', container, '-d', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
       '-p', '127.0.0.1::5432', 'postgres:16-alpine', stdout=subprocess.DEVNULL)
    for _ in range(60):
        if subprocess.run(['docker', 'exec', container, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres'],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
            break
        time.sleep(0.5)
    else:
        raise RuntimeError('PostgreSQL startup timed out')
    time.sleep(1)
    psql(container, 'postgres', (ROOT / 'db/cluster.sql').read_text(encoding='utf-8'), database='postgres')
    for migration in sorted((ROOT / 'db/migrations').glob('*.sql')):
        psql(container, 'mai_migrator', 'SET ROLE mai_owner;\nBEGIN;\n' + migration.read_text(encoding='utf-8') + '\nCOMMIT;')
    psql(container, 'mai_migrator', (ROOT / 'db/seed/reference.sql').read_text(encoding='utf-8'))
    psql(container, 'mai_migrator', (ROOT / 'tests/load/seed.sql').read_text(encoding='utf-8'), 'session_seed=' + uuid4().hex)
    history = 'SET ROLE mai_owner;\nSET search_path = mai;\n' + (ROOT / 'tests/load/add_history.sql').read_text(encoding='utf-8')
    for _ in range(20):
        psql(container, 'mai_migrator', history)
    psql(container, 'postgres', 'VACUUM ANALYZE;')
    port = subprocess.check_output(['docker', 'port', container, '5432'], text=True).strip().rsplit(':', 1)[1]
    return port


def explain(connection, sql):
    plan = connection.execute('EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) ' + sql).fetchone()[0][0]
    return plan


def nodes(plan):
    found = [plan['Node Type'] + (' ' + plan['Index Name'] if 'Index Name' in plan else '')]
    for child in plan.get('Plans', []):
        found += nodes(child)
    return found


def scans(plan):
    return sorted({n for n in nodes(plan['Plan']) if 'Scan' in n})


def measure_query(connection, sql, drop, repeat, settings=()):
    times, buffers, plan_text = [], None, None
    with connection.transaction(force_rollback=True):
        for setting in settings:
            connection.execute(f'SET LOCAL {setting}')
        for index in drop:
            connection.execute(f'DROP INDEX {index}')
        explain(connection, sql)  # warm the cache
        for _ in range(repeat):
            plan = explain(connection, sql)
            times.append(plan['Execution Time'])
            top = plan['Plan']
            buffers = top.get('Shared Hit Blocks', 0) + top.get('Shared Read Blocks', 0)
        used = scans(plan)
        plan_text = '\n'.join(r[0] for r in connection.execute('EXPLAIN (COSTS OFF) ' + sql).fetchall())
    return dict(ms=round(statistics.median(times), 2), buffers=buffers, scans=used, plan=plan_text)


def measure_insert(connection, drop, triggers, repeat):
    totals, trigger_ms = [], []
    for _ in range(repeat):
        with connection.transaction(force_rollback=True):
            for index in drop:
                connection.execute(f'DROP INDEX {index}')
            if not triggers:
                connection.execute('ALTER TABLE ledger DISABLE TRIGGER USER')
            connection.execute(PREPARE_BATCH)
            plan = explain(connection, INSERT_LEDGER)
            totals.append(plan['Execution Time'])
            trigger_ms.append(sum(t['Time'] for t in plan.get('Triggers', [])))
    rows = plan['Plan'].get('Actual Rows', 0) or 5000
    return dict(ms=round(statistics.median(totals), 1), trigger_ms=round(statistics.median(trigger_ms), 1),
                rows=rows)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--repeat', type=int, default=7)
    parser.add_argument('--json', type=Path)
    parser.add_argument('--keep', action='store_true', help='keep the container for manual EXPLAIN')
    options = parser.parse_args()
    container = 'loyalty-perf-' + uuid4().hex[:10]
    try:
        port = build(container)
        with psycopg.connect(host='127.0.0.1', port=port, dbname='mai_points', user='postgres',
                             autocommit=True) as connection:
            connection.execute('SET search_path = mai')
            names = ['students', 'lessons', 'attendances', 'operations', 'ledger']
            counts = dict(zip(names, connection.execute(
                'SELECT ' + ', '.join(f'(SELECT count(*) FROM {name})' for name in names)).fetchone()))
            student = connection.execute('SELECT min(id) + 2500 FROM students').fetchone()[0]
            first, last = connection.execute(
                "SELECT min(lesson_date), max(lesson_date) FROM lessons WHERE slot_no = 1").fetchone()
            day = last - timedelta(days=3)
            sizes = dict(connection.execute("""SELECT c.relname, pg_relation_size(c.oid)
                FROM pg_class c WHERE c.relname IN ('ledger', 'ledger_pkey', 'ledger_operation_idx', 'ledger_student_idx')
                """).fetchall())
            queries = []
            for qid, title, template, drop in QUERIES:
                sql = template.format(student=student, first=first, last=last, day=day)
                with_index = measure_query(connection, sql, [], options.repeat)
                without = measure_query(connection, sql, drop, options.repeat)
                queries.append(dict(id=qid, title=title, sql=' '.join(sql.split()), dropped=drop,
                                    with_index=with_index, without_index=without))
                print(f"{qid}: {with_index['ms']} ms / {with_index['buffers']} buf {with_index['scans']}"
                      f"  ->  without: {without['ms']} ms / {without['buffers']} buf {without['scans']}", flush=True)
            # The planner assumes slow random reads (random_page_cost = 4, an HDD default).
            # With data in memory or on SSD the usual value is 1.1: check Q4 again.
            tuning = []
            for qid, title, template, drop in QUERIES:
                if not qid.startswith('Q4'):
                    continue
                sql = template.format(student=student, first=first, last=last, day=day)
                tuned = measure_query(connection, sql, [], options.repeat, ['random_page_cost = 1.1'])
                tuning.append(dict(id=qid, setting='random_page_cost = 1.1', result=tuned))
                print(f"{qid} random_page_cost=1.1: {tuned['ms']} ms / {tuned['buffers']} buf {tuned['scans']}", flush=True)
            inserts = {}
            for name, drop, triggers in [('indexes+triggers', [], True),
                                         ('no_secondary+triggers', LEDGER_SECONDARY, True),
                                         ('indexes_only', [], False),
                                         ('no_secondary_only', LEDGER_SECONDARY, False)]:
                inserts[name] = measure_insert(connection, drop, triggers, max(3, options.repeat // 2))
                print('insert', name, inserts[name], flush=True)
            server = connection.execute('SHOW server_version').fetchone()[0]
        result = dict(server=server, counts=counts, student=student, day=str(day), period=[str(first), str(last)],
                      sizes=sizes, queries=queries, tuning=tuning, inserts=inserts, repeat=options.repeat)
        print(json.dumps({k: v for k, v in result.items() if k != 'queries'}, ensure_ascii=False, indent=1))
        if options.json:
            options.json.write_text(
    json.dumps(result, ensure_ascii=False, indent=1) + '\n',
    encoding='utf-8',
)
    finally:
        if options.keep:
            print('Container kept:', container, flush=True)
        else:
            subprocess.run(
                ['docker', 'rm', '-f', container],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL
            )


if __name__ == '__main__':
    main()
