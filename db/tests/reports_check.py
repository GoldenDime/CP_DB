"""Run db/reports/01-04 as mai_report on control data and compare with known results."""
import csv
import io
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PERIOD = {'starts_on': '2020-09-01', 'ends_on': '2020-11-01'}

# Each case: report file, psql variables, expected rows without the header.
CASES = [
    ('01_group_attendance_rank', {'min_marks': '1'}, [
        # place, place_in_course, group, course, marks, present, rate_pct, vs_average_pp
        ['1', '1', 'ANL-A1', '1', '16', '14', '87.5', '9.4'],
        ['1', '1', 'ANL-A3', '1', '8', '7', '87.5', '9.4'],
        ['3', '1', 'ANL-B1', '2', '8', '6', '75.0', '-3.1'],
        ['4', '3', 'ANL-A2', '1', '16', '10', '62.5', '-15.6'],
    ]),
    # HAVING count(*) >= 10 removes the small groups A3 and B1.
    ('01_group_attendance_rank', {'min_marks': '10'}, [
        ['1', '1', 'ANL-A1', '1', '16', '14', '87.5', '12.5'],
        ['2', '2', 'ANL-A2', '1', '16', '10', '62.5', '-12.5'],
    ]),
    ('02_attendance_month_over_month', {}, [
        # group, month, marks, rate_pct, previous_month, previous_rate_pct, change_pp
        ['Все группы', '2020-09-01', '24', '75.0', '', '', ''],
        ['Все группы', '2020-10-01', '24', '79.2', '2020-09-01', '75.0', '4.2'],
        ['ANL-A1', '2020-09-01', '8', '75.0', '', '', ''],
        ['ANL-A1', '2020-10-01', '8', '100.0', '2020-09-01', '75.0', '25.0'],
        ['ANL-A2', '2020-09-01', '8', '50.0', '', '', ''],
        ['ANL-A2', '2020-10-01', '8', '75.0', '2020-09-01', '50.0', '25.0'],
        ['ANL-A3', '2020-09-01', '4', '100.0', '', '', ''],
        ['ANL-A3', '2020-10-01', '4', '75.0', '2020-09-01', '100.0', '-25.0'],
        ['ANL-B1', '2020-09-01', '4', '100.0', '', '', ''],
        ['ANL-B1', '2020-10-01', '4', '50.0', '2020-09-01', '100.0', '-50.0'],
    ]),
    ('03_running_balance', {'starts_on': '2000-01-01', 'ends_on': '2100-01-01'}, [
        # no, Moscow time, movement, amount, running_balance, debt
        ['1', '2020-09-07 12:00:00', 'Начисление за посещение', '10', '10', '0'],
        ['2', '2020-09-14 12:00:00', 'Начисление за посещение', '10', '20', '0'],
        ['3', '2020-09-20 10:00:00', 'Покупка', '-20', '0', '0'],
        ['4', '2020-09-21 10:00:00', 'Отмена начисления', '-10', '-10', '10'],
        ['5', '2020-10-05 12:00:00', 'Начисление за посещение', '10', '0', '0'],
        ['6', '2020-10-12 12:00:00', 'Начисление за посещение', '10', '10', '0'],
    ]),
    # The window covers the whole history, the period only filters the rows.
    ('03_running_balance', {'starts_on': '2020-10-01', 'ends_on': '2020-11-01'}, [
        ['5', '2020-10-05 12:00:00', 'Начисление за посещение', '10', '0', '0'],
        ['6', '2020-10-12 12:00:00', 'Начисление за посещение', '10', '10', '0'],
    ]),
    ('04_groups_below_threshold', {'threshold_pct': '80', 'min_marks': '1'}, [
        # group, course, students, lessons, marks, absences, rate_pct, gap_pp
        ['ANL-A2', '1', '4', '4', '16', '6', '62.5', '17.5'],
        ['ANL-B1', '2', '2', '4', '8', '2', '75.0', '5.0'],
    ]),
    ('04_groups_below_threshold', {'threshold_pct': '80', 'min_marks': '10'}, [
        ['ANL-A2', '1', '4', '4', '16', '6', '62.5', '17.5'],
    ]),
    ('04_groups_below_threshold', {'threshold_pct': '60', 'min_marks': '1'}, []),
]


def psql(container, *args, **kwargs):
    return subprocess.run(['docker', 'exec', '-i', container, 'psql', '-X', '-v', 'ON_ERROR_STOP=1',
                           '-d', 'mai_points', *args], check=True, text=True, capture_output=True, **kwargs).stdout


def verify(container):
    subprocess.run(['docker', 'cp', str(ROOT / 'db/reports'), container + ':/tmp/reports'], check=True)
    psql(container, '-U', 'postgres', input=(ROOT / 'db/tests/analytics-fixture.sql').read_text())
    focus = psql(container, '-U', 'postgres', '-At', '-c',
                 "SELECT id FROM mai.users WHERE email = 'analytics.anl-a2.1@students.fixture.invalid'").strip()
    balance = psql(container, '-U', 'postgres', '-At', '-c',
                   f'SELECT value FROM mai.balances WHERE student_id = {int(focus)}').strip()
    assert balance == '10', f'fixture balance {balance}, expected 10'
    for report, variables, expected in CASES:
        values = dict(PERIOD, student_id=focus, **variables)
        arguments = [item for name, value in values.items() for item in ('-v', f'{name}={value}')]
        output = psql(container, '-U', 'mai_report', '--csv', *arguments, '-f', f'/tmp/reports/{report}.sql')
        rows = list(csv.reader(io.StringIO(output)))[1:]
        assert rows == expected, f'{report} {variables}:\n got {rows}\n expected {expected}'
        print('Verified report', report, variables, flush=True)
