"""Install a private PG16, start the actual HTTP service and run the local load profile."""

import argparse
import contextlib
import os
from pathlib import Path
import secrets
import socket
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]


def run(*args, **kwargs):
    return subprocess.run(args, text=True, check=True, **kwargs)


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def database(stack, tmp, pg_bin):
    if pg_bin:
        version = run(str(pg_bin / "postgres"), "--version", capture_output=True).stdout
        if not version.startswith("postgres (PostgreSQL) 16."):
            raise ValueError(f"PostgreSQL 16 is required, got {version.strip()}")
        psql = (
            str(pg_bin / "psql") if (pg_bin / "psql").exists() else shutil.which("psql")
        )
        if not psql:
            raise ValueError("psql must be installed in --pg-bin or on PATH")
        data = tmp / "pgdata"
        ctl = str(pg_bin / "pg_ctl")
        run(
            str(pg_bin / "initdb"),
            "-D",
            str(data),
            "-U",
            "postgres",
            "--auth=trust",
            "--encoding=UTF8",
            "--locale=C",
            stdout=subprocess.DEVNULL,
        )
        port = free_port()
        run(
            ctl,
            "-D",
            str(data),
            "-l",
            str(tmp / "postgres.log"),
            "-o",
            f"-h 127.0.0.1 -p {port} -k ''",
            "-w",
            "start",
            stdout=subprocess.DEVNULL,
        )
        stack.callback(
            subprocess.run,
            [ctl, "-D", str(data), "-m", "fast", "-w", "stop"],
            stdout=subprocess.DEVNULL,
        )
        return port, [psql, "-h", "127.0.0.1", "-p", str(port)], None
    container = run(
        "docker",
        "run",
        "--rm",
        "-d",
        "-e",
        "POSTGRES_HOST_AUTH_METHOD=trust",
        "-p",
        "127.0.0.1::5432",
        "postgres:16-alpine",
        capture_output=True,
    ).stdout.strip()
    stack.callback(
        subprocess.run, ["docker", "stop", container], stdout=subprocess.DEVNULL
    )
    for _ in range(120):
        if (
            subprocess.run(
                [
                    "docker",
                    "exec",
                    container,
                    "pg_isready",
                    "-h",
                    "127.0.0.1",
                    "-U",
                    "postgres",
                ],
                stdout=subprocess.DEVNULL,
            ).returncode
            == 0
        ):
            break
        time.sleep(0.25)
    else:
        raise RuntimeError("PostgreSQL startup timed out")
    port = (
        run("docker", "port", container, "5432", capture_output=True)
        .stdout.strip()
        .rsplit(":", 1)[1]
    )
    return port, ["docker", "exec", "-i", container, "psql"], container


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--seconds", type=int, default=60, help="duration of the 200-user mixed profile"
    )
    parser.add_argument("--submissions", type=int, default=20, choices=[20, 100, 500])
    parser.add_argument(
        "--import-groups", type=int, default=20, choices=[20, 100, 1000]
    )
    parser.add_argument(
        "--pg-bin",
        type=Path,
        help="directory of native PostgreSQL 16 binaries for an isolated local cluster",
    )
    parser.add_argument("--output", type=Path, help="optional JSON results path")
    parser.add_argument(
        "--history-days",
        type=int,
        default=1,
        help="attended days per initial student (1-100)",
    )
    parser.add_argument(
        "--history-step-days",
        type=int,
        default=1,
        help="days added between reconciliation samples (1-100)",
    )
    args = parser.parse_args()
    if not (1 <= args.history_days <= 100 and 1 <= args.history_step_days <= 100):
        parser.error("history-day counts must be between 1 and 100")
    if args.seconds <= 0:
        parser.error("--seconds must be positive")
    with contextlib.ExitStack() as stack:
        tmp = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix="mai-load-")))
        binary = tmp / "bsserver"
        run("go", "build", "-o", str(binary), "./cmd/bsserver", cwd=ROOT / "backend")
        port, psql, container = database(stack, tmp, args.pg_bin)
        psql += ["-X", "-v", "ON_ERROR_STOP=1"]
        run(
            *psql,
            "-U",
            "postgres",
            input=(ROOT / "db/cluster.sql").read_text(),
            stdout=subprocess.DEVNULL,
        )
        db = f"postgresql://mai_app@127.0.0.1:{port}/mai_points?sslmode=disable"
        api_port = free_port()
        env = dict(
            os.environ,
            BS_MIGRATIONS=str(ROOT / "db/migrations"),
            BS_REFERENCE=str(ROOT / "db/seed/reference.sql"),
            BS_HTTP_ADDR=f"127.0.0.1:{api_port}",
            BS_DB_DSN=db,
            BS_MIGRATOR_DSN=db.replace("mai_app@", "mai_migrator@"),
            BS_OTP_SECRET=secrets.token_hex(32),
            BS_ENV="test",
            BS_DATASET="empty",
            BS_LOG_DIR="",
            BS_IMPORT_FILE="",
        )
        run(str(binary), "init", env=env, stdout=subprocess.DEVNULL)
        for src in [
            ROOT / "tests/load/report-fixture.sql",
            ROOT / "db/reports/semester.sql",
        ]:
            if container:
                run(
                    "docker",
                    "cp",
                    str(src),
                    f"{container}:/tmp/{src.name}",
                    stdout=subprocess.DEVNULL,
                )
            else:
                shutil.copyfile(src, tmp / src.name)
        fixture = (
            "/tmp/report-fixture.sql" if container else str(tmp / "report-fixture.sql")
        )
        run(*psql, "-U", "postgres", "-d", "mai_points", "-f", fixture)
        seed = secrets.token_hex(32)
        run(
            *psql,
            "-U",
            "mai_migrator",
            "-d",
            "mai_points",
            "-v",
            f"session_seed={seed}",
            input=(ROOT / "tests/load/seed.sql").read_text(),
            stdout=subprocess.DEVNULL,
        )
        log = stack.enter_context((tmp / "api.log").open("w"))
        proc = subprocess.Popen([str(binary), "serve"], env=env, stdout=log, stderr=log)

        def stop(child):
            child.terminate()
            child.wait(timeout=15)

        stack.callback(stop, proc)
        empty_schedule = tmp / "worker-schedule.json"
        empty_schedule.write_text('{"source":"local-profile","groups":[]}')
        worker_log = stack.enter_context((tmp / "worker.log").open("w"))
        worker = subprocess.Popen(
            [str(binary), "worker"],
            env=dict(env, BS_IMPORT_FILE=str(empty_schedule)),
            stdout=worker_log,
            stderr=worker_log,
        )
        stack.callback(stop, worker)
        host = f"http://127.0.0.1:{api_port}"
        for _ in range(100):
            try:
                with urllib.request.urlopen(host + "/readyz", timeout=1) as response:
                    if response.status == 200:
                        break
            except OSError:
                time.sleep(0.1)
        else:
            raise RuntimeError("API readiness timed out")
        result = tmp / "stats.json"
        load_env = dict(
            env,
            LOAD_DB=db.replace("mai_app@", "mai_migrator@"),
            LOAD_HISTORY_DAYS=str(args.history_days),
            LOAD_HISTORY_STEP=str(args.history_step_days),
            LOAD_API_PID=str(proc.pid),
            LOAD_WORKER_PID=str(worker.pid),
            LOAD_HOST=host,
            LOAD_SEED=seed,
            LOAD_BINARY=str(binary),
            LOAD_IMPORT_GROUPS=str(args.import_groups),
            LOAD_SECONDS=str(args.seconds),
            LOAD_SUBMISSIONS=str(args.submissions),
            LOAD_RESULT=str(result),
        )
        run(sys.executable, str(ROOT / "tests/load/profile.py"), env=load_env)
        contents = result.read_text()
        if args.output:
            args.output.write_text(contents, encoding="utf-8")
        print(contents)


if __name__ == "__main__":
    main()
