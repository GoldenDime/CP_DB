"""Install and test the schema in an isolated PostgreSQL 16 Docker container."""
import os
from pathlib import Path
import subprocess
import sys
import time
from uuid import uuid4

import reports_check

ROOT = Path(__file__).resolve().parents[2]


def command(*args, **kwargs):
    return subprocess.run(args, check=True, text=True, **kwargs)


def main():
    container = 'loyalty-db-test-' + uuid4().hex[:10]
    try:
        command('docker', 'run', '--name', container, '-d',
                '-e', 'POSTGRES_HOST_AUTH_METHOD=trust', '-p', '127.0.0.1::5432', 'postgres:16-alpine',
                stdout=subprocess.DEVNULL)
        for attempt in range(60):
            ready = subprocess.run(['docker', 'exec', container, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres'],
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            if ready.returncode == 0:
                break
            time.sleep(0.5)
        else:
            raise RuntimeError('PostgreSQL startup timed out')
        command('docker', 'exec', '-i', container, 'psql', '-U', 'postgres', '-v', 'ON_ERROR_STOP=1',
                input=(ROOT / 'db/cluster.sql').read_text(), stdout=subprocess.DEVNULL)
        for migration in sorted((ROOT / 'db/migrations').glob('*.sql')):
            command('docker', 'exec', '-i', container, 'psql', '-U', 'mai_migrator', '-d', 'mai_points',
                    '-v', 'ON_ERROR_STOP=1', input='SET ROLE mai_owner;\nBEGIN;\n' + migration.read_text(encoding='utf-8') + '\nCOMMIT;',
                    stdout=subprocess.DEVNULL)
            print('Applied', migration.name, flush=True)
        command('docker', 'exec', container, 'psql', '-U', 'postgres', '-v', 'ON_ERROR_STOP=1',
                '-c', 'CREATE ROLE admin_test LOGIN IN ROLE mai_admin', stdout=subprocess.DEVNULL)
        command('docker', 'exec', container, 'psql', '-U', 'postgres', '-v', 'ON_ERROR_STOP=1',
                '-c', 'CREATE ROLE admin_other LOGIN IN ROLE mai_admin', stdout=subprocess.DEVNULL)
        command('docker', 'cp', str(ROOT / 'db/seed'), container + ':/tmp/seed')
        for relative in ['db/seed/reference.sql', 'db/seed/demo.sql', 'db/tests/load.sql']:
            # demo.sql resolves \ir and the \copy CSV paths against the seed directory.
            command('docker', 'exec', '-i', '-w', '/tmp/seed', container, 'psql', '-U', 'mai_migrator',
                    '-d', 'mai_points', '-v', 'ON_ERROR_STOP=1', input=(ROOT / relative).read_text(),
                    stdout=subprocess.DEVNULL)
            print('Verified', relative, flush=True)
            if relative == 'db/seed/reference.sql':
                for source in ['db/reports/semester.sql', 'tests/load/report-fixture.sql']:
                    command('docker', 'cp', str(ROOT / source), container + ':/tmp/' + Path(source).name)
                command('docker', 'exec', container, 'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres',
                        '-d', 'mai_points', '-f', '/tmp/report-fixture.sql', stdout=subprocess.DEVNULL)
                print('Verified semester metrics as mai_report', flush=True)
        reports_check.verify(container)
        port = subprocess.check_output(['docker', 'port', container, '5432'], text=True).strip().rsplit(':', 1)[1]
        environment = dict(os.environ, DB_HOST='127.0.0.1', DB_PORT=port, DB_NAME='mai_points')
        command(sys.executable, '-m', 'pytest', '-q', str(ROOT / 'db/tests/test_db_rules.py'), env=environment)
    finally:
        subprocess.run(['docker', 'rm', '-f', container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == '__main__':
    main()
