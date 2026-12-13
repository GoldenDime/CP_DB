#!/bin/sh
set -eu
compose() {
    if command -v docker-compose >/dev/null 2>&1; then
        docker-compose "$@"
    else
        docker compose "$@"
    fi
}
compose ps -a
compose exec -T api bsserver daily-check
compose exec -T worker awk '/"msg":"import_run"/ { last=$0 } END { if (last == "") { print "No import result in current log"; exit 1 }; print last }' /var/log/bs/import.log
compose logs --since 24h worker | awk '/"msg":"(job_failed|balance_mismatch|import_unknown_slot|import_conflicting_lesson|import_existing_lesson_changed)"/'
